package mirror

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestKittyProbeReplyAndOwnedDeletion(t *testing.T) {
	probe := KittyProbe(741)
	payload, ok := strings.CutPrefix(probe, "\x1b_Ga=q,t=d,f=100,i=741;")
	if !ok || !strings.HasSuffix(payload, "\x1b\\") {
		t.Fatal("expected an ID-correlated, direct PNG capability query")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(payload, "\x1b\\"))
	img, decodeErr := png.Decode(bytes.NewReader(raw))
	if err != nil || decodeErr != nil || img.Bounds() != image.Rect(0, 0, 1, 1) {
		t.Fatal("invalid probe image")
	}
	var parser uv.EventDecoder
	for _, test := range []struct {
		packet           string
		matched, success bool
	}{
		{"\x1b_Gi=741;OK\x1b\\", true, true},
		{"\x9fGi=741;OK\x9c", true, true},
		{"\x1b_Gi=741,p=1;ENOENT\x1b\\", true, false},
		{"\x1b_Gi=741;OKAY\x1b\\", true, false},
		{"\x1b_Gi=742;OK\x1b\\", false, false},
		{"\x1b[24;79R", false, false},
	} {
		n, event := parser.Decode([]byte(test.packet))
		matched, success := KittyReply(event, 741)
		if n != len(test.packet) || matched != test.matched || success != test.success {
			t.Fatalf("reply recognition %q: consumed %d, matched %t, success %t", test.packet, n, matched, success)
		}
	}
	if KittyDelete(741) != "\x1b_Ga=d,d=I,i=741,q=2\x1b\\" || KittyDelete(0) != "" || KittyProbe(0) != "" {
		t.Fatal("unscoped query or deletion")
	}
}

func TestKittyFrameReassemblesWithBoundedChunks(t *testing.T) {
	var data bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	img := image.NewNRGBA(image.Rect(0, 0, 129, 27))
	if err := encoder.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	raw, err := KittyFrame(86, data.Bytes(), 5, 7, 17, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, ansi.SaveCursor+ansi.CursorPosition(6, 8)) || !strings.HasSuffix(raw, ansi.RestoreCursor) {
		t.Fatal("cursor placement or restoration missing")
	}
	chunks := strings.Split(strings.TrimSuffix(strings.TrimPrefix(raw, ansi.SaveCursor+ansi.CursorPosition(6, 8)), ansi.RestoreCursor), "\x1b\\")
	if len(chunks) < 3 || chunks[len(chunks)-1] != "" {
		t.Fatal("expected multiple terminated chunks")
	}
	chunks = chunks[:len(chunks)-1]
	var decoded bytes.Buffer
	for i, chunk := range chunks {
		header, payload, ok := strings.Cut(chunk, ";")
		want := "\x1b_G"
		if i == 0 {
			want += "a=T,t=d,f=100,i=86,p=1,c=17,r=10,z=1,C=1,"
		}
		if i == len(chunks)-1 {
			want += "q=1,m=0"
		} else {
			want += "q=1,m=1"
		}
		if !ok || header != want || len(payload) > 4096 || len(payload)%4 != 0 || len(payload) == 0 {
			t.Fatalf("invalid chunk %d: control %q, payload len %d", i, header, len(payload))
		}
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			t.Fatal(err)
		}
		decoded.Write(b)
	}
	if !bytes.Equal(decoded.Bytes(), data.Bytes()) {
		t.Fatal("terminal received different PNG bytes")
	}
}

func TestKittyFrameRefusesInvalidPlacementAndInput(t *testing.T) {
	valid, _ := base64.StdEncoding.DecodeString(kittyProbePNG)
	for _, test := range []struct {
		id         uint32
		x, y, w, h int
		data       []byte
	}{
		{0, 0, 0, 1, 1, valid}, {1, -1, 0, 1, 1, valid}, {1, 0, 0, 0, 1, valid},
		{1, 65535, 0, 1, 1, valid}, {1, 0, 65534, 1, 2, valid}, {1, 0, 0, 1, 1, valid[:len(valid)-1]},
		{1, 0, 0, 1, 1, make([]byte, kittyMaxPNGBytes+1)},
	} {
		if output, err := KittyFrame(test.id, test.data, test.x, test.y, test.w, test.h); err == nil || output != "" {
			t.Fatal("invalid image or placement emitted terminal bytes")
		}
	}
}
