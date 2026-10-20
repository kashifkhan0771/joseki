package joseki

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
)

// Loader finds the source of a template by its name.
// Env.Get uses it, and you can write your own, for example to read
// templates from a database.
type Loader interface {
	Load(name string) (string, error)
}

// DirLoader reads templates from files in a folder on disk.
// Names use "/" and are relative to the folder, like "pages/home.html".
// Names that try to leave the folder, like "../secret", are refused.
func DirLoader(dir string) Loader {
	return FSLoader(os.DirFS(dir))
}

// FSLoader reads templates from a file system, like an embed.FS.
// Names follow the fs.FS rules, so "../secret" and "/etc/passwd" are refused.
func FSLoader(fsys fs.FS) Loader {
	return fsLoader{fsys: fsys}
}

type fsLoader struct {
	fsys fs.FS
}

func (l fsLoader) Load(name string) (string, error) {
	content, err := fs.ReadFile(l.fsys, name)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

// MapLoader serves templates from a map of name to source.
// It keeps its own copy, so changing the map later has no effect.
func MapLoader(templates map[string]string) Loader {
	return mapLoader(maps.Clone(templates))
}

type mapLoader map[string]string

func (l mapLoader) Load(name string) (string, error) {
	source, found := l[name]
	if !found {
		// wrap fs.ErrNotExist so callers can check for a missing
		// template the same way for every loader
		return "", fmt.Errorf("template %q: %w", name, fs.ErrNotExist)
	}
	return source, nil
}
