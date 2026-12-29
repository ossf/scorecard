// Copyright 2024 OpenSSF Scorecard Authors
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

package azuredevopsrepo

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/microsoft/azure-devops-go-api/azuredevops/v7"

	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/internal/redirectguard"
)

const (
	repoDir      = "repo*"
	repoFilename = "azuredevopsrepo*.zip"
	maxSize      = 100 * 1024 * 1024 // 100MB limit
)

var (
	errUnexpectedStatusCode = errors.New("unexpected status code")
	errZipNotFound          = errors.New("zip not found")
	errNoCommits            = errors.New("repository has no commits")
	errInvalidFilePath      = errors.New("invalid zip file: contains file path outside of target directory")
	errFileTooLarge         = errors.New("file too large, possible zip bomb")
)

type zipHandler struct {
	client *azuredevops.Client
	// httpClient sends the archive request client builds.
	httpClient *http.Client
	errSetup   error
	once       *sync.Once
	ctx        context.Context
	repourl    *Repo
	// baseURL is the Azure DevOps instance the archive is downloaded
	// from, such as https://dev.azure.com.
	baseURL     string
	tempDir     string
	tempZipFile string
	files       []string
}

func newZipHandler(client *azuredevops.Client, baseURL string) *zipHandler {
	return &zipHandler{
		client:  client,
		baseURL: baseURL,
		// The archive endpoint may redirect to storage on another host.
		// The request carries the token in Authorization, which Go keeps
		// on a redirect to the same hostname on another port or scheme,
		// or to a subdomain. redirectguard drops it on any change of
		// origin.
		httpClient: &http.Client{Transport: redirectguard.New(nil)},
	}
}

func (z *zipHandler) init(ctx context.Context, repourl *Repo) {
	z.errSetup = nil
	z.once = new(sync.Once)
	z.ctx = ctx
	z.repourl = repourl
}

func (z *zipHandler) setup() error {
	z.once.Do(func() {
		if err := z.cleanup(); err != nil {
			z.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}
		defer func() {
			if err := z.removeArchive(); err != nil && z.errSetup == nil {
				z.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			}
		}()

		if err := z.getZipfile(); errors.Is(err, errNoCommits) {
			// A repository with no commits has no files to list.
			return
		} else if err != nil {
			z.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}

		if err := z.extractZip(); err != nil {
			z.errSetup = sce.WithMessage(sce.ErrScorecardInternal, err.Error())
			return
		}
	})

	return z.errSetup
}

func (z *zipHandler) getZipfile() error {
	tempDir, err := os.MkdirTemp("", repoDir)
	if err != nil {
		return fmt.Errorf("os.MkdirTemp: %w", err)
	}
	// Set before the download, so cleanup removes the directory whether
	// or not the download succeeds.
	z.tempDir = tempDir
	// The archive goes next to the extraction directory, not into it, so
	// the local path holds only the repository's files.
	repoFile, err := os.CreateTemp("", repoFilename)
	if err != nil {
		return fmt.Errorf("%w io.Copy: %w", errZipNotFound, err)
	}
	defer repoFile.Close()
	z.tempZipFile = repoFile.Name()

	// The zip download API is not exposed in the Azure DevOps Go SDK, so we need to construct the request manually.
	baseURL := fmt.Sprintf(
		"%s/%s/%s/_apis/git/repositories/%s/items",
		z.baseURL,
		z.repourl.organization,
		z.repourl.project,
		z.repourl.id)

	queryParams := url.Values{}
	queryParams.Add("path", "/")
	queryParams.Add("download", "true")
	queryParams.Add("api-version", "7.1-preview.1")
	queryParams.Add("resolveLfs", "true")
	queryParams.Add("$format", "zip")

	v := z.repourl.version()
	queryParams.Add("versionDescriptor.versionType", string(*v.VersionType))
	queryParams.Add("versionDescriptor.version", *v.Version)

	parsedURL := fmt.Sprintf("%s?%s", baseURL, queryParams.Encode())

	req, err := z.client.CreateRequestMessage(
		z.ctx,
		http.MethodGet,
		parsedURL,
		"7.1",
		nil,
		"",
		"application/zip",
		map[string]string{},
	)
	if err != nil {
		return fmt.Errorf("client.CreateRequestMessage: %w", err)
	}

	res, err := z.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("httpClient.Do: %w", err)
	}
	defer res.Body.Close()
	if (res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusBadRequest) && z.repourl.noCommits() {
		return errNoCommits
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("client.SendRequest: %w", z.client.UnwrapError(res))
	}

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status code %d", errUnexpectedStatusCode, res.StatusCode)
	}

	if _, err := io.Copy(repoFile, res.Body); err != nil {
		return fmt.Errorf("io.Copy: %w", err)
	}

	return nil
}

// removeArchive deletes the downloaded archive once it has been extracted.
func (z *zipHandler) removeArchive() error {
	if z.tempZipFile == "" {
		return nil
	}
	if err := os.Remove(z.tempZipFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}
	z.tempZipFile = ""
	return nil
}

func (z *zipHandler) getLocalPath() (string, error) {
	if err := z.setup(); err != nil {
		return "", fmt.Errorf("error during zipHandler.setup: %w", err)
	}
	absTempDir, err := filepath.Abs(z.tempDir)
	if err != nil {
		return "", fmt.Errorf("error during filepath.Abs: %w", err)
	}
	return absTempDir, nil
}

func (z *zipHandler) extractZip() error {
	zipReader, err := zip.OpenReader(z.tempZipFile)
	if err != nil {
		return fmt.Errorf("zip.OpenReader: %w", err)
	}
	defer zipReader.Close()

	destinationPrefix := filepath.Clean(z.tempDir) + string(os.PathSeparator)
	z.files = make([]string, 0, len(zipReader.File))
	for _, file := range zipReader.File {
		//nolint:gosec // G305: Handling of file paths is done below
		filenamepath := filepath.Join(z.tempDir, file.Name)
		if !strings.HasPrefix(filepath.Clean(filenamepath), destinationPrefix) {
			return errInvalidFilePath
		}

		if err := os.MkdirAll(filepath.Dir(filenamepath), 0o755); err != nil {
			return fmt.Errorf("error during os.MkdirAll: %w", err)
		}

		if file.FileInfo().IsDir() {
			continue
		}

		if err := extractEntry(file, filenamepath); err != nil {
			return err
		}

		filename := strings.TrimPrefix(filenamepath, destinationPrefix)
		z.files = append(z.files, filepath.ToSlash(filename))
	}
	return nil
}

// extractEntry writes a single zip entry to filenamepath, enforcing the
// per-entry size cap. The defers guarantee both the destination file and the
// entry reader are closed on every return path, including the error ones.
func extractEntry(file *zip.File, filenamepath string) error {
	outFile, err := os.OpenFile(filenamepath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("os.OpenFile: %w", err)
	}
	defer outFile.Close()

	rc, err := file.Open()
	if err != nil {
		return fmt.Errorf("file.Open: %w", err)
	}
	defer rc.Close()

	// Allow one byte past the limit so an entry that is exactly maxSize still
	// succeeds while anything larger trips the check below.
	written, err := io.Copy(outFile, io.LimitReader(rc, maxSize+1))
	if err != nil {
		return fmt.Errorf("%w io.Copy: %w", errZipNotFound, err)
	}
	if written > maxSize {
		return errFileTooLarge
	}
	return nil
}

func (z *zipHandler) listFiles(predicate func(string) (bool, error)) ([]string, error) {
	if err := z.setup(); err != nil {
		return nil, fmt.Errorf("error during zipHandler.setup: %w", err)
	}
	ret := make([]string, 0)
	for _, file := range z.files {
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

func (z *zipHandler) getFile(filename string) (*os.File, error) {
	if err := z.setup(); err != nil {
		return nil, fmt.Errorf("error during zipHandler.setup: %w", err)
	}
	f, err := os.Open(filepath.Join(z.tempDir, filename))
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	return f, nil
}

func (z *zipHandler) cleanup() error {
	if err := os.RemoveAll(z.tempDir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}

	z.files = nil
	return nil
}
