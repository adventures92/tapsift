// Kitty graphics uses application program commands to transmit an image and
// place it at the terminal cursor. Each returned string is one complete write.
package mirror

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	kittyChunkBytes  = 4096
	kittyMaxPNGBytes = 8 << 20
	kittyMaxCells    = 65535
	// A complete 1x1 black RGB PNG. A query decodes it without displaying it.
	kittyProbePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNgYGAAAAAEAAH2FzhVAAAAAElFTkSuQmCC"
)

// KittyProbe asks whether the terminal can accept a directly transmitted PNG.
// A query ID must be nonzero and belong to the pending probe.
func KittyProbe(id uint32) string {
	if id == 0 {
		return ""
	}
	return ansi.KittyGraphics([]byte(kittyProbePNG), fmt.Sprintf("a=q,t=d,f=100,i=%d", id))
}

// KittyReply recognizes a parsed Kitty response for this ID. Terminal-supplied
// error text stays out of the UI. A timeout must be handled by the caller.
func KittyReply(msg any, id uint32) (matched, ok bool) {
	reply, recognized := msg.(uv.KittyGraphicsEvent)
	if !recognized || id == 0 || reply.Options.ID <= 0 || uint64(reply.Options.ID) != uint64(id) {
		return false, false
	}
	return true, bytes.Equal(reply.Payload, []byte("OK"))
}

// KittyFrame builds one display operation for a PNG from a trusted encoder
// or a validated capture. x and y are zero-based terminal cells. cols and
// rows are the destination extent already fitted by the caller. The same
// image and placement IDs replace the previous frame.
func KittyFrame(id uint32, data []byte, x, y, cols, rows int) (string, error) {
	if id == 0 || cols < 1 || rows < 1 || cols > kittyMaxCells || rows > kittyMaxCells ||
		x < 0 || y < 0 || x > kittyMaxCells-cols || y > kittyMaxCells-rows {
		return "", errors.New("invalid terminal image ID or placement")
	}
	if len(data) > kittyMaxPNGBytes {
		return "", errors.New("terminal image exceeds the 8 MiB limit")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !bytes.HasSuffix(data, []byte("\x00\x00\x00\x00IEND\xaeB\x60\x82")) {
		return "", errors.New("expected a complete PNG for terminal display")
	}
	if config.Width > 4096 || config.Height > 4096 || config.Width*config.Height > 8<<20 {
		return "", errors.New("terminal image exceeds the dimension or pixel limit")
	}
	// Each complete block of 3072 source bytes becomes exactly 4096 base64
	// bytes. Only the first APC carries image and placement parameters.
	const block = kittyChunkBytes / 4 * 3
	var output strings.Builder
	output.Grow(base64.StdEncoding.EncodedLen(len(data)) + 128 + 16*(len(data)/block+1))
	output.WriteString(ansi.SaveCursor)
	output.WriteString(ansi.CursorPosition(x+1, y+1))
	options := fmt.Sprintf("a=T,t=d,f=100,i=%d,p=1,c=%d,r=%d,z=1,C=1,", id, cols, rows)
	var encoded [kittyChunkBytes]byte
	for len(data) > 0 {
		n := min(block, len(data))
		output.WriteString("\x1b_G")
		output.WriteString(options)
		options = ""
		if n == len(data) {
			output.WriteString("q=1,m=0;")
		} else {
			output.WriteString("q=1,m=1;")
		}
		base64.StdEncoding.Encode(encoded[:], data[:n])
		output.Write(encoded[:base64.StdEncoding.EncodedLen(n)])
		output.WriteString("\x1b\\")
		data = data[n:]
	}
	output.WriteString(ansi.RestoreCursor)
	return output.String(), nil
}

// KittyDelete removes only the placements and backing data for this image.
func KittyDelete(id uint32) string {
	if id == 0 {
		return ""
	}
	return ansi.KittyGraphics(nil, fmt.Sprintf("a=d,d=I,i=%d,q=2", id))
}
