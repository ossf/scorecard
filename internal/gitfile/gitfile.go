// Copyright 2025 OpenSSF Scorecard Authors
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

// Package gitfile defines functionality to list and fetch files after temporarily cloning a git repo.
package gitfile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/ossf/scorecard/v5/clients"
)

const (
	repoDir = "repo*"
	// pinnedRef holds a commit fetched by SHA.
	pinnedRef = "refs/scorecard/pinned"
)

type Handler struct {
	errSetup  error
	ctx       context.Context
	once      *sync.Once
	cloneURL  string
	gitRepo   *git.Repository
	tempDir   string
	commitSHA string
	files     []string
}

func (h *Handler) Init(ctx context.Context, cloneURL, commitSHA string) {
	h.errSetup = nil
	h.once = new(sync.Once)
	h.ctx = ctx
	h.cloneURL = cloneURL
	h.commitSHA = commitSHA
	h.files = nil
}

func (h *Handler) setup() error {
	h.once.Do(func() {
		if err := clients.ValidateCommitSHA(h.commitSHA); err != nil {
			h.errSetup = err
			return
		}

		tempDir, err := os.MkdirTemp("", repoDir)
		if err != nil {
			h.errSetup = err
			return
		}
		h.tempDir = tempDir
		h.gitRepo, err = git.PlainClone(h.tempDir, false, &git.CloneOptions{
			URL: h.cloneURL,
			// TODO: auth may be required for private repos
			Depth:        1, // currently only use the git repo for files, dont need history
			SingleBranch: true,
			// https://github.com/go-git/go-git/issues/545#issuecomment-1353681676
			Tags: git.NoTags,
		})
		if err != nil {
			h.errSetup = err
			return
		}

		if h.commitSHA != clients.HeadSHA {
			hash := plumbing.NewHash(h.commitSHA)
			// The shallow clone holds only the branch tip, which a push after
			// the commit was resolved moves past it: fetch the commit by SHA.
			if _, err := h.gitRepo.CommitObject(hash); err != nil {
				err := h.gitRepo.FetchContext(h.ctx, &git.FetchOptions{
					RefSpecs: []config.RefSpec{config.RefSpec(h.commitSHA + ":" + pinnedRef)},
					Depth:    1,
					Tags:     git.NoTags,
				})
				if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
					h.errSetup = fmt.Errorf("fetch specified commit: %w", err)
					return
				}
			}
			wt, err := h.gitRepo.Worktree()
			if err != nil {
				h.errSetup = err
				return
			}
			if err := wt.Checkout(&git.CheckoutOptions{Hash: hash}); err != nil {
				h.errSetup = fmt.Errorf("checkout specified commit: %w", err)
				return
			}
		}

		// go-git is not thread-safe so list the files inside this sync.Once and save them
		// https://github.com/go-git/go-git/issues/773
		files, err := enumerateFiles(h.gitRepo, h.tempDir)
		if err != nil {
			h.errSetup = err
			return
		}
		h.files = files
	})
	return h.errSetup
}

func (h *Handler) GetLocalPath() (string, error) {
	if err := h.setup(); err != nil {
		return "", fmt.Errorf("setup: %w", err)
	}
	return h.tempDir, nil
}

func (h *Handler) ListFiles(predicate func(string) (bool, error)) ([]string, error) {
	if err := h.setup(); err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	var files []string
	for _, f := range h.files {
		shouldInclude, err := predicate(f)
		if err != nil {
			return nil, fmt.Errorf("error applying predicate to file %s: %w", f, err)
		}

		if shouldInclude {
			files = append(files, f)
		}
	}
	return files, nil
}

// ShouldList reports whether a tree entry belongs in a file listing. A
// symlink is listed only when its target, resolved inside root, is a regular
// file. Links that escape the checkout, dangle, or point at a directory are
// left out, so no check fails on a file it can't read. Archive mode skips
// every symlink.
func ShouldList(root *os.Root, f *object.File) bool {
	if f.Mode != filemode.Symlink {
		return true
	}
	info, err := root.Stat(f.Name)
	return err == nil && info.Mode().IsRegular()
}

func enumerateFiles(repo *git.Repository, rootDir string) ([]string, error) {
	ref, err := repo.Head()
	if err != nil {
		return nil, fmt.Errorf("git.Head: %w", err)
	}

	commit, err := repo.CommitObject(ref.Hash())
	if err != nil {
		return nil, fmt.Errorf("git.CommitObject: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("git.Commit.Tree: %w", err)
	}

	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, fmt.Errorf("os.OpenRoot: %w", err)
	}
	defer root.Close()

	var files []string
	err = tree.Files().ForEach(func(f *object.File) error {
		if ShouldList(root, f) {
			files = append(files, f.Name)
			return nil
		}
		return removeUnresolvedLink(root, f)
	})
	if err != nil {
		return nil, fmt.Errorf("git.Tree.Files: %w", err)
	}

	return files, nil
}

// removeUnresolvedLink deletes a symlink from the checkout when its target
// can't be resolved inside root, because it escapes the checkout or dangles.
// GetFile already refuses such links, but tools given the local path, such
// as OSV-Scanner, open files on their own and would follow them. Links to
// directories inside root are kept. f is an entry ShouldList left out, which
// is always a symlink.
func removeUnresolvedLink(root *os.Root, f *object.File) error {
	if _, err := root.Stat(f.Name); err == nil {
		return nil
	}
	if err := root.Remove(f.Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing symlink %s: %w", f.Name, err)
	}
	return nil
}

func (h *Handler) GetFile(filename string) (*os.File, error) {
	if err := h.setup(); err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}

	// Open the file within the checkout root. os.OpenInRoot keeps the read
	// contained even when the requested name resolves through a symlink that
	// the clone materialized on disk pointing outside the repo.
	f, err := os.OpenInRoot(h.tempDir, filename)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	return f, nil
}

func (h *Handler) Cleanup() error {
	if err := os.RemoveAll(h.tempDir); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("os.Remove: %w", err)
	}
	return nil
}
