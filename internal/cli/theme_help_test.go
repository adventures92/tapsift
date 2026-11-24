package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/adventures92/tapsift/internal/brand"
	"github.com/adventures92/tapsift/internal/themes"
)

func TestHelpListsEveryRegisteredTheme(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if err := Run(t.Context(), []string{"--help"}, strings.NewReader(""), &out, &diagnostics, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(themes.Names(), "terminal") {
		if !strings.Contains(out.String(), "\n  "+name) {
			t.Fatalf("help omits registered theme %s", name)
		}
	}
	if diagnostics.Len() != 0 {
		t.Fatal("help emitted a diagnostic")
	}
	if !strings.HasPrefix(out.String(), brand.Banner()) {
		t.Fatalf("help does not open with the logo banner:\n%s", out.String())
	}
}
