// Copyright 2021 Security Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gitlabrepo

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go"

	sce "github.com/ossf/scorecard/v5/errors"
)

const (
	repoDir      = "project*"
	repoFilename = "gitlabproject*.tar.gz"
)

var (
	errTarballNotFound  = errors.New("tarball not found")
	errTarballCorrupted = errors.New("corrupted tarball")
	errNotFound         = errors.New("not found")
	errHTTPStatus       = errors.New("unexpected HTTP status")
	errNoCommits        = errors.New("repository has no commits")
	errZipSlip          = errors.New("ZipSlip path detected")
	errTooManyRedirects = errors.New("stopped after 10 redirects")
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
	errSetup error
	once     *sync.Once
	ctx      context.Context
	repo     *gitlab.Project
	repourl  *Repo
	// baseURL is the GitLab instance archive and CI lint requests go to.
	// Empty means https:// and the repository's host.
	baseURL     string
	commitSHA   string
	tempDir     string
	tempTarFile string
	files       []string
	// extracted is set once tempDir holds the repository's files: the
	// extracted tarball, or none for a repository with no commits.
	extracted bool
}

type gitLabLint struct {
	MergedYaml string   `json:"merged_yaml"`
	Errors     []string `json:"errors"`
	Warnings   []string `json:"warnings"`
	Valid      bool     `json:"valid"`
}

func (handler *tarballHandler) init(ctx context.Context, repourl *Repo, repo *gitlab.Project, commitSHA string) {
	handler.errSetup = nil
	handler.once = new(sync.Once)
	handler.ctx = ctx
	handler.repo = repo
	handler.repourl = repourl
	handler.commitSHA = commitSHA
}

func (handler *tarballHandler) setup() error {
	handler.once.Do(func() {
		// cleanup any previous state.
		if err := handler.cleanup(); err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}

		defer func() {
			if err := handler.removeArchive(); err != nil && handler.errSetup == nil {
				handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			}
		}()

		// setup tem dir/files and download repo tarball.
		if err := handler.getTarball(); errors.Is(err, errNoCommits) {
			// A repository with no commits has no files to list, and its
			// local path is the empty extraction directory.
			handler.extracted = true
			return
		} else if err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}

		// extract file names and content from tarball.
		if err := handler.extractTarball(); err != nil {
			handler.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
		}
	})
	return handler.errSetup
}

func (handler *tarballHandler) instanceURL() string {
	if handler.baseURL != "" {
		return handler.baseURL
	}
	return "https://" + handler.repourl.Host()
}

func (handler *tarballHandler) getTarball() error {
	url := fmt.Sprintf("%s/api/v4/projects/%d/repository/archive.tar.gz?sha=%s",
		handler.instanceURL(), handler.repo.ID, handler.commitSHA)

	// Create a temp file.  This automatically appends a random number to the name.
	tempDir, err := os.MkdirTemp("", repoDir)
	if err != nil {
		return fmt.Errorf("os.MkdirTemp: %w", err)
	}
	// Set before the download, so cleanup removes the directory whether
	// or not the download succeeds.
	handler.tempDir = tempDir
	// The archive and the CI lint response go next to the extraction
	// directory, not into it, so the local path holds only the listed
	// files.
	repoFile, err := os.CreateTemp("", repoFilename)
	if err != nil {
		return fmt.Errorf("os.CreateTemp: %w", err)
	}
	defer repoFile.Close()
	handler.tempTarFile = repoFile.Name()
	err = handler.apiFunction(url, tempDir, repoFile)
	// A 400 or 404 is expected only for a repository with no commits.
	if errors.Is(err, errNotFound) && handler.repourl.noCommits() {
		return errNoCommits
	}
	if err != nil {
		return fmt.Errorf("gitlab.apiFunction: %w", err)
	}
	// Gitlab url for pulling combined ci, read at the archive's commit.
	url = fmt.Sprintf("%s/api/v4/projects/%d/ci/lint?content_ref=%s",
		handler.instanceURL(), handler.repo.ID, handler.commitSHA)
	ciFile, err := os.CreateTemp("", "gitlabscorecard_lint*.json")
	if err != nil {
		return fmt.Errorf("os.CreateTemp: %w", err)
	}
	defer os.Remove(ciFile.Name())
	defer ciFile.Close()
	// A failed CI lint request leaves the merged CI file empty and the
	// download continues. CI lint can return 401 or 403 for a readable
	// repository, such as one with CI/CD disabled or private pipelines.
	// Only the Packaging check reads the file, and it doesn't run on
	// GitLab; revisit this if Packaging is ever enabled for GitLab.
	var result gitLabLint
	if err := handler.apiFunction(url, tempDir, ciFile); err == nil {
		byteValue, err := os.ReadFile(ciFile.Name())
		if err != nil {
			return fmt.Errorf("os.ReadFile: %w", err)
		}
		if err := json.Unmarshal(byteValue, &result); err != nil {
			result = gitLabLint{}
		}
	}

	ciYaml, err := os.Create(tempDir + "/gitlabscorecard_flattened_ci.yaml")
	if err != nil {
		return fmt.Errorf("os.CreateTemp: %w", err)
	}
	defer ciYaml.Close()
	_, err = ciYaml.WriteString(result.MergedYaml)
	if err != nil {
		return fmt.Errorf("os.File.WriteString: %w", err)
	}
	err = ciYaml.Sync()
	if err != nil {
		return fmt.Errorf("os.File.Sync: %w", err)
	}

	filename := strings.TrimPrefix(ciYaml.Name(), filepath.Clean(handler.tempDir)+string(os.PathSeparator))
	handler.files = append(handler.files, filepath.ToSlash(filename))
	return nil
}

func checkTokenRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errTooManyRedirects
	}
	if req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
		req.Header.Del("PRIVATE-TOKEN")
	}
	return nil
}

func (handler *tarballHandler) apiFunction(url, tempDir string, repoFile *os.File) error {
	req, err := http.NewRequestWithContext(handler.ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("http.NewRequestWithContext: %w", err)
	}
	if token := tokenForHost(handler.repourl.Host()); token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}
	// The archive endpoint commonly 302s to object storage or a CDN. Go only
	// strips a fixed set of well-known auth headers across a redirect, so the
	// PRIVATE-TOKEN would otherwise be replayed to whatever host we land on.
	// Drop it once the redirect leaves the original host or scheme so the
	// credential is never handed to a third party or sent over plain http.
	// Copy the default client so any caller configuration is kept.
	client := *http.DefaultClient
	client.CheckRedirect = checkTokenRedirect
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("http.Client.Do: %w", err)
	}
	defer resp.Body.Close()

	// A failed HTTP response is not the content requested, so it is never
	// written to repoFile.
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest:
		return fmt.Errorf("%w (HTTP %d): %s", errNotFound, resp.StatusCode, url)
	default:
		return fmt.Errorf("%w %d: %s", errHTTPStatus, resp.StatusCode, url)
	}
	if _, err := io.Copy(repoFile, resp.Body); err != nil {
		// This can happen if the connection drops or the server times out.
		return fmt.Errorf("io.Copy: %w", err)
	}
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
	handler.extracted = true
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
	// setup skips a tarball it could not download or extract. tempDir is
	// then empty, and filepath.Abs would return the working directory.
	if !handler.extracted {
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

func (handler *tarballHandler) cleanup() error {
	if err := os.RemoveAll(handler.tempDir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}

	// Remove old file so we don't iterate through them.
	handler.files = nil
	handler.tempDir = ""
	handler.extracted = false
	return nil
}
