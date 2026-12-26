package cactus

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// skipDirs are never part of an upload.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true, "venv": true, ".idea": true, ".vscode": true}

// projectFile is where the CLI remembers the project of a directory.
const projectFile = ".cactus-project"

// MaxUpload is the size of the largest archive that the API accepts.
const MaxUpload = 10 << 20

// Why a file is not part of an upload.
type Why string

const (
	LeftSecret  Why = "may hold secrets"
	LeftIgnored Why = IgnoreFile
	LeftAlways  Why = "never sent"
)

// File is a file of an upload.
type File struct {
	Name string `json:"name"` // relative, with slashes
	Size int64  `json:"size"`
}

// Left is a file or a directory that an upload leaves out. The name of a
// directory ends with a slash.
type Left struct {
	Name string `json:"name"`
	Why  Why    `json:"why"`
}

// Files lists what an upload of dir sends and what it leaves out, sorted by
// name. These are left out: files such as .env, what IgnoreFile names, links,
// and the directories of Git, editors, virtual environments and caches.
func Files(dir string) (send []File, left []Left, err error) {
	rules, err := loadRules(dir)
	if err != nil {
		return nil, nil, err
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		why, out := rules.left(name, d.IsDir())
		if d.IsDir() {
			if skipDirs[d.Name()] {
				why, out = LeftAlways, true
			}
			if out {
				left = append(left, Left{name + "/", why})
				return filepath.SkipDir
			}
			return nil
		}
		// Links and special files stay out of uploads. .git is a file in a worktree.
		if !d.Type().IsRegular() || d.Name() == projectFile || d.Name() == ".git" || strings.HasSuffix(d.Name(), ".pyc") {
			why, out = LeftAlways, true
		}
		if out {
			left = append(left, Left{name, why})
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		send = append(send, File{name, info.Size()})
		return nil
	})
	sort.Slice(send, func(i, j int) bool { return send[i].Name < send[j].Name })
	sort.Slice(left, func(i, j int) bool { return left[i].Name < left[j].Name })
	return send, left, err
}

// ZipDir archives what Files says is sent. The same tree always gives the same
// archive.
func ZipDir(dir string) ([]byte, error) {
	files, _, err := Files(dir)
	if err != nil {
		return nil, err
	}
	return ZipFiles(dir, files)
}

// ZipFiles archives files of dir, in their order.
func ZipFiles(dir string, files []File) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, file := range files {
		name := file.Name
		f, err := os.Open(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(info.Mode().Perm())
		w, err := zw.CreateHeader(h)
		if err == nil {
			_, err = io.Copy(w, f)
		}
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
