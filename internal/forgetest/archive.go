// Copyright 2026 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package forgetest

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// EntryType is the kind of an archive entry.
type EntryType int

const (
	// File is a regular file holding Body.
	File EntryType = iota
	// Symlink is a symbolic link to Linkname.
	Symlink
	// Hardlink is a hard link to Linkname. Zip archives have no hard links,
	// so zip archives leave these entries out.
	Hardlink
)

// Entry is one entry of a repository archive.
type Entry struct {
	// Name is the path from the repository root, slash separated. It may
	// hold ".." to name a path outside the extraction directory.
	Name string
	// Body is a file's content.
	Body string
	// Linkname is a link's target. For a hard link, a relative target names
	// another entry, as Name does.
	Linkname string
	Type     EntryType
}

// tarGz returns entries as a gzipped tarball whose paths sit under the
// top-level directory top, as GitHub and GitLab archives do. Each parent
// directory gets its own entry before its first child, except a directory
// that another entry names as a link.
func tarGz(top string, entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := &tarWriter{Writer: tar.NewWriter(gz), top: top, dirs: map[string]bool{}, links: map[string]bool{}}
	for _, e := range entries {
		if e.Type != File {
			tw.links[e.Name] = true
		}
	}
	if err := tw.writeDir(""); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if err := tw.writeParents(e.Name); err != nil {
			return nil, err
		}
		if err := tw.writeEntry(e); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("tar close: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("gzip close: %w", err)
	}
	return buf.Bytes(), nil
}

type tarWriter struct {
	*tar.Writer
	dirs  map[string]bool
	links map[string]bool
	top   string
}

func (tw *tarWriter) path(name string) string {
	if name == "" {
		return tw.top
	}
	return tw.top + "/" + name
}

func (tw *tarWriter) writeDir(name string) error {
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: tw.path(name) + "/", Mode: 0o755}); err != nil {
		return fmt.Errorf("tar directory %s: %w", name, err)
	}
	return nil
}

// writeParents writes the directory entries name needs that are not
// written yet, outermost first. A name holding ".." gets none.
func (tw *tarWriter) writeParents(name string) error {
	if strings.Contains(name, "..") {
		return nil
	}
	var parents []string
	for d := path.Dir(name); d != "." && !tw.dirs[d] && !tw.links[d]; d = path.Dir(d) {
		parents = append(parents, d)
	}
	for i := len(parents) - 1; i >= 0; i-- {
		tw.dirs[parents[i]] = true
		if err := tw.writeDir(parents[i]); err != nil {
			return err
		}
	}
	return nil
}

func (tw *tarWriter) writeEntry(e Entry) error {
	hdr := &tar.Header{Name: tw.path(e.Name), Mode: 0o644}
	switch e.Type {
	case Symlink:
		hdr.Typeflag, hdr.Linkname, hdr.Mode = tar.TypeSymlink, e.Linkname, 0o777
	case Hardlink:
		hdr.Typeflag, hdr.Linkname = tar.TypeLink, e.Linkname
		if !path.IsAbs(e.Linkname) {
			hdr.Linkname = tw.path(e.Linkname)
		}
	default:
		hdr.Typeflag, hdr.Size = tar.TypeReg, int64(len(e.Body))
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar header %s: %w", e.Name, err)
	}
	if e.Type != File {
		return nil
	}
	if _, err := tw.Write([]byte(e.Body)); err != nil {
		return fmt.Errorf("tar body %s: %w", e.Name, err)
	}
	return nil
}

// zipArchive returns entries as a zip archive with paths at the root, as
// Azure DevOps archives have. A symbolic link is stored as Unix tools store
// it: an entry with the link mode whose content is the target.
func zipArchive(entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.Name, Method: zip.Deflate}
		body := e.Body
		switch e.Type {
		case Hardlink:
			continue
		case Symlink:
			hdr.SetMode(fs.ModeSymlink | 0o777)
			body = e.Linkname
		default:
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, fmt.Errorf("zip header %s: %w", e.Name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, fmt.Errorf("zip body %s: %w", e.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("zip close: %w", err)
	}
	return buf.Bytes(), nil
}
