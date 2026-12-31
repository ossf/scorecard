// Copyright 2021 OpenSSF Scorecard Authors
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

package githubrepo

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/go-github/v82/github"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

const (
	repoDir      = "repo*"
	repoFilename = "githubrepo*.tar.gz"
)

var (
	errTarballNotFound   = errors.New("tarball not found")
	errTarballCorrupted  = errors.New("corrupted tarball")
	errTarballHTTPStatus = errors.New("unexpected tarball HTTP status")
	errNoCommits         = errors.New("repository has no commits")
	errZipSlip           = errors.New("ZipSlip path detected")
)

func extractAndValidateArchivePath(path, dest string) (string, error) {
	const splitLength = 2
	// The tarball will have a top-level directory which contains all the repository files.
	// Discard the directory and only keep the actual files.
	names := strings.SplitN(path, "/", splitLength)
	if len(names) < splitLength {
		return dest, nil
	}
	if names[1] == "" {
		return dest, nil
	}
	// Check for ZipSlip: https://snyk.io/research/zip-slip-vulnerability
	cleanpath := filepath.Join(dest, names[1])
	if !strings.HasPrefix(cleanpath, filepath.Clean(dest)+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: %s", errZipSlip, names[1])
	}
	return cleanpath, nil
}

type tarballHandler struct {
	errSetup    error
	once        *sync.Once
	ctx         context.Context
	repo        *github.Repository
	httpClient  *http.Client
	commitSHA   string
	tempDir     string
	noCommits   bool
	tempTarFile string
	files       []string
}

// init prepares the handler to download repo's archive at commitSHA.
// noCommits reports that the repository had no commits when the client
// was initialized, so a missing archive means an empty repository.
func (handler *tarballHandler) init(ctx context.Context, repo *github.Repository, commitSHA string,
	noCommits bool,
) {
	handler.errSetup = nil
	handler.once = new(sync.Once)
	handler.ctx = ctx
	handler.repo = repo
	handler.commitSHA = commitSHA
	handler.noCommits = noCommits
}

func (handler *tarballHandler) setup() error {
	handler.once.Do(func() {
		// Cleanup any previous state.
		if err := handler.cleanup(); err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}
		defer func() {
			if err := handler.removeArchive(); err != nil && handler.errSetup == nil {
				handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			}
		}()

		// Setup temp dir/files and download repo tarball.
		if err := handler.getTarball(); errors.Is(err, errNoCommits) {
			// A repository with no commits, such as an empty "someorg/.github"
			// repository, has no files to list.
			// https://github.com/ossf/scorecard/issues/3076
			tempDir, err := os.MkdirTemp("", repoDir)
			if err != nil {
				handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
				return
			}
			handler.tempDir = tempDir
			return
		} else if err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}

		// Extract file names and content from tarball.
		if err := handler.extractTarball(); err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
		}
	})
	return handler.errSetup
}

func (handler *tarballHandler) getTarball() error {
	url := handler.repo.GetArchiveURL()
	url = strings.Replace(url, "{archive_format}", "tarball/", 1)
	if strings.EqualFold(handler.commitSHA, clients.HeadSHA) {
		url = strings.Replace(url, "{/ref}", "", 1)
	} else {
		url = strings.Replace(url, "{/ref}", handler.commitSHA, 1)
	}
	req, err := http.NewRequestWithContext(handler.ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("http.NewRequestWithContext: %w", err)
	}
	resp, err := handler.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("handler.httpClient.Do: %w", err)
	}
	defer resp.Body.Close()

	// A failed HTTP response is not a repository archive. A 400 or 404 is
	// expected only for a repository with no commits.
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest {
		if handler.noCommits {
			return errNoCommits
		}
		return fmt.Errorf("%w: %s", errTarballNotFound, url)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w %d: %s", errTarballHTTPStatus, resp.StatusCode, url)
	}

	// Create a temp file. This automatically appends a random number to the name.
	tempDir, err := os.MkdirTemp("", repoDir)
	if err != nil {
		return fmt.Errorf("os.MkdirTemp: %w", err)
	}
	// Set before the download, so cleanup removes the directory whether
	// or not the download succeeds.
	handler.tempDir = tempDir
	// The archive goes next to the extraction directory, not into it, so
	// the local path holds only the repository's files.
	repoFile, err := os.CreateTemp("", repoFilename)
	if err != nil {
		return fmt.Errorf("os.CreateTemp: %w", err)
	}
	defer repoFile.Close()
	handler.tempTarFile = repoFile.Name()
	if _, err := io.Copy(repoFile, resp.Body); err != nil {
		// This can happen if the connection drops or the server gateway times out.
		return fmt.Errorf("%w io.Copy: %w", errTarballCorrupted, err)
	}

	return nil
}

// removeArchive deletes the downloaded archive once it has been extracted.
func (handler *tarballHandler) removeArchive() error {
	if handler.tempTarFile == "" {
		return nil
	}
	if err := os.Remove(handler.tempTarFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}
	handler.tempTarFile = ""
	return nil
}

// ensureDir creates dirpath and any missing parents under root, allowing
// existing directories while rejecting files and symbolic links along the path.
func ensureDir(root, dirpath string) error {
	rel, err := filepath.Rel(root, dirpath)
	if err != nil {
		return fmt.Errorf("filepath.Rel: %w", err)
	}
	if rel == "." {
		return nil
	}
	cur := root
	for part := range strings.SplitSeq(rel, string(os.PathSeparator)) {
		cur = filepath.Join(cur, part)
		if err := os.Mkdir(cur, 0o755); err != nil {
			if errors.Is(err, os.ErrExist) {
				if info, statErr := os.Lstat(cur); statErr == nil && info.IsDir() {
					continue
				}
			}
			return fmt.Errorf("error during os.Mkdir: %w", err)
		}
	}
	return nil
}

//nolint:gocognit
func (handler *tarballHandler) extractTarball() error {
	in, err := os.OpenFile(handler.tempTarFile, os.O_RDONLY, 0o644)
	if err != nil {
		return fmt.Errorf("os.OpenFile: %w", err)
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("%w: gzip.NewReader %v %w", errTarballCorrupted, handler.tempTarFile, err)
	}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w tarReader.Next: %w", errTarballCorrupted, err)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			dirpath, err := extractAndValidateArchivePath(header.Name, handler.tempDir)
			if err != nil {
				return err
			}
			if dirpath == filepath.Clean(handler.tempDir) {
				continue
			}

			if err := ensureDir(filepath.Clean(handler.tempDir), dirpath); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size <= 0 {
				continue
			}
			filenamepath, err := extractAndValidateArchivePath(header.Name, handler.tempDir)
			if err != nil {
				return err
			}

			if err := ensureDir(filepath.Clean(handler.tempDir), filepath.Dir(filenamepath)); err != nil {
				return err
			}
			outFile, err := os.Create(filenamepath)
			if err != nil {
				return fmt.Errorf("os.Create: %w", err)
			}

			//nolint:gosec
			// Potential for DoS vulnerability via decompression bomb.
			// Since such an attack will only impact a single shard, ignoring this for now.
			if _, err := io.Copy(outFile, tr); err != nil {
				return fmt.Errorf("%w io.Copy: %w", errTarballCorrupted, err)
			}
			outFile.Close()
			filename := strings.TrimPrefix(filenamepath, filepath.Clean(handler.tempDir)+string(os.PathSeparator))
			handler.files = append(handler.files, filepath.ToSlash(filename))
		case tar.TypeXGlobalHeader, tar.TypeSymlink:
			continue
		default:
			log.Printf("Unknown file type %s: '%s'", header.Name, string(header.Typeflag))
			continue
		}
	}
	return nil
}

func (handler *tarballHandler) listFiles(predicate func(string) (bool, error)) ([]string, error) {
	if err := handler.setup(); err != nil {
		return nil, fmt.Errorf("error during tarballHandler.setup: %w", err)
	}
	ret := make([]string, 0)
	for _, file := range handler.files {
		matches, err := predicate(file)
		if err != nil {
			return nil, err
		}
		if matches {
			ret = append(ret, file)
		}
	}
	return ret, nil
}

func (handler *tarballHandler) getLocalPath() (string, error) {
	if err := handler.setup(); err != nil {
		return "", fmt.Errorf("error during tarballHandler.setup: %w", err)
	}
	// filepath.Abs would turn an unset directory into the working directory.
	if handler.tempDir == "" {
		return "", fmt.Errorf("%w: repository contents unavailable", errTarballNotFound)
	}
	absTempDir, err := filepath.Abs(handler.tempDir)
	if err != nil {
		return "", fmt.Errorf("error during filepath.Abs: %w", err)
	}
	return absTempDir, nil
}

func (handler *tarballHandler) getFile(filename string) (*os.File, error) {
	if err := handler.setup(); err != nil {
		return nil, fmt.Errorf("error during tarballHandler.setup: %w", err)
	}
	f, err := os.Open(filepath.Join(handler.tempDir, filename))
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	return f, nil
}

func (handler *tarballHandler) cleanup() error {
	if err := os.RemoveAll(handler.tempDir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}
	// Remove old files so we don't iterate through them.
	handler.files = nil
	return nil
}
