package main

import (
	"path/filepath"
	"testing"

	"github.com/romnn/tailsync/internal/engine"
)

func TestParseFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		value string
		// want is the zero value if the value is refused.
		want engine.Folder
	}{
		// Devices that name no folder have always called theirs `tailsync`.
		{"/data/sync", engine.Folder{Name: "tailsync", Path: "/data/sync"}},
		{"notes=/data/notes", engine.Folder{Name: "notes", Path: "/data/notes"}},
		{"notes=sub", engine.Folder{Name: "notes", Path: filepath.Join(here, "sub")}},

		// The shell leaves the `~` after a name to tailsync.
		{"notes=~/notes", engine.Folder{Name: "notes", Path: "/home/ada/notes"}},
		{"notes=~", engine.Folder{Name: "notes", Path: "/home/ada"}},
		{"~ada/notes", engine.Folder{Name: "tailsync", Path: filepath.Join(here, "~ada/notes")}},

		// A path can contain the character that ends a name.
		{"/data/a=b", engine.Folder{Name: "tailsync", Path: "/data/a=b"}},
		{"./a=b", engine.Folder{Name: "tailsync", Path: filepath.Join(here, "a=b")}},
		{"notes=/data/a=b", engine.Folder{Name: "notes", Path: "/data/a=b"}},

		{"", engine.Folder{}},
		{"notes=", engine.Folder{}},
		{"=/data", engine.Folder{}},
		{"Notes=/data", engine.Folder{}},
		{"my notes=/data", engine.Folder{}},
	} {
		got, err := parseFolder(test.value, "/home/ada")
		if refused := test.want == (engine.Folder{}); (err != nil) != refused || got != test.want {
			t.Errorf("parsing %q: got %+v, %v, want %+v", test.value, got, err, test.want)
		}
	}
}
