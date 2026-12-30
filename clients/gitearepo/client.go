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

package gitearepo

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ossf/scorecard/v5/clients"
)

const (
	maxArchiveEntries  = 100000
	maxArchiveBytes    = 200 << 20
	defaultCommitDepth = 30
)

var (
	errUnsupportedRepoType   = errors.New("unsupported repository type for gitearepo client")
	errUnexpectedStatus      = errors.New("unexpected HTTP status from Gitea/Forgejo API")
	errEmptyRepo             = errors.New("repository has no commits")
	errInvalidFilePath       = errors.New("invalid file path")
	errRepoNotInitialized    = errors.New("gitea client: repository not initialized")
	errArchiveTooManyEntries = errors.New("archive has too many entries")
	errArchiveTooLarge       = errors.New("archive is too large")
	errArchivePathOutsideTop = errors.New("archive contains a path outside top-level directory")
	errArchiveUnsafePath     = errors.New("archive contains an unsafe path")
)

type apiRepo struct {
	CreatedAt     time.Time `json:"created_at"`
	DefaultBranch string    `json:"default_branch"`
	Archived      bool      `json:"archived"`
}

type apiBranch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
}

type apiCommit struct {
	SHA     string `json:"sha"`
	Created string `json:"created"`
	Commit  struct {
		Message   string `json:"message"`
		Committer struct {
			Date time.Time `json:"date"`
			Name string    `json:"name"`
		} `json:"committer"`
	} `json:"commit"`
	Author struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"author"`
}

type apiIssue struct {
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	User      struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"user"`
	Number int64 `json:"number"`
}

type apiRelease struct {
	CreatedAt time.Time `json:"created_at"`
	TagName   string    `json:"tag_name"`
	Target    string    `json:"target_commitish"`
	URL       string    `json:"url"`
	Assets    []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
	Draft      bool `json:"draft"`
	Prerelease bool `json:"prerelease"`
}

type apiUser struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

type apiStatus struct {
	Context     string `json:"context"`
	Status      string `json:"status"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
}

type apiWebhook struct {
	Config struct {
		URL         string `json:"url"`
		InsecureSSL string `json:"insecure_ssl"`
	} `json:"config"`
	ID     int64 `json:"id"`
	Active bool  `json:"active"`
}

type apiActionRunsResponse struct {
	WorkflowRuns []struct {
		CreatedAt  time.Time `json:"created_at"`
		URL        string    `json:"html_url"`
		HeadSHA    string    `json:"head_sha"`
		Status     string    `json:"status"`
		Conclusion string    `json:"conclusion"`
	} `json:"workflow_runs"`
}

// Client implements clients.RepoClient for Gitea, Forgejo, and Codeberg.
type Client struct {
	ctx        context.Context
	httpClient *http.Client
	baseURL    string
	token      string
	repo       *Repo
	repoInfo   *apiRepo
	commitSHA  string
	// snapshotDir is the extracted repository; tempDir is its parent when
	// the archive has a top-level directory, so Close removes both.
	tempDir     string
	snapshotDir string
	commitDepth int
	emptyRepo   bool
}

// CreateGiteaClient creates a new RepoClient for a Gitea, Forgejo, or Codeberg host.
func CreateGiteaClient(ctx context.Context, host string) (clients.RepoClient, error) {
	baseURL := host
	if !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	token := tokenForHost(host)

	return &Client{
		ctx: ctx,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// A token for one origin must not follow a redirect to
				// another, or a hostile redirect could capture it.
				if len(via) > 0 && (req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme) {
					req.Header.Del("Authorization")
				}
				return nil
			},
		},
		baseURL: baseURL,
		token:   token,
	}, nil
}

// tokenForHost returns the token configured for host, and nothing else. A
// token for a different instance is never sent, so a GITEA_AUTH_TOKEN for one
// self-hosted instance cannot reach Codeberg or another Forgejo.
func tokenForHost(host string) string {
	host = strings.TrimSpace(host)
	if _, after, ok := strings.Cut(host, "://"); ok {
		host = after
	}
	host = strings.TrimRight(host, "/")
	if strings.EqualFold(host, CodebergHost) {
		return strings.TrimSpace(os.Getenv("CODEBERG_AUTH_TOKEN"))
	}
	for _, envKey := range []string{giteaHostEnv, forgejoHostEnv} {
		configured := normalizeHost(os.Getenv(envKey))
		if configured == "" || !strings.EqualFold(host, configured) {
			continue
		}
		if envKey == forgejoHostEnv {
			return strings.TrimSpace(os.Getenv("FORGEJO_AUTH_TOKEN"))
		}
		return strings.TrimSpace(os.Getenv("GITEA_AUTH_TOKEN"))
	}
	return ""
}

// normalizeHost strips a scheme and trailing slash from a configured host.
func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if _, after, ok := strings.Cut(host, "://"); ok {
		host = after
	}
	return strings.TrimRight(host, "/")
}

func (c *Client) doGet(endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "token "+c.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	return resp, nil
}

func (c *Client) getJSON(path string, target any) (int, error) {
	endpoint := c.baseURL + path
	resp, err := c.doGet(endpoint)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%w: %d for %s", errUnexpectedStatus, resp.StatusCode, path)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return resp.StatusCode, fmt.Errorf("decoding response from %s: %w", path, err)
	}
	return resp.StatusCode, nil
}

func (c *Client) apiRepoPath() string {
	return fmt.Sprintf("/api/v1/repos/%s/%s", url.PathEscape(c.repo.owner), url.PathEscape(c.repo.repo))
}

func (c *Client) ref() string {
	if c.commitSHA != "" && !strings.EqualFold(c.commitSHA, clients.HeadSHA) {
		return c.commitSHA
	}
	if c.repoInfo != nil && c.repoInfo.DefaultBranch != "" {
		return c.repoInfo.DefaultBranch
	}
	return "main"
}

// InitRepo initializes the client for the given repository and commit SHA.
// A HEAD commit is resolved to the default branch's current commit, so later
// reads use that snapshot and do not follow pushes made after initialization.
func (c *Client) InitRepo(repo clients.Repo, commitSHA string, commitDepth int) error {
	r, ok := repo.(*Repo)
	if !ok {
		return fmt.Errorf("%w: %T", errUnsupportedRepoType, repo)
	}
	if commitDepth <= 0 {
		commitDepth = defaultCommitDepth
	}
	c.repo = r
	c.commitSHA = commitSHA
	c.commitDepth = commitDepth
	c.tempDir = ""
	c.snapshotDir = ""
	c.emptyRepo = false

	var info apiRepo
	if _, err := c.getJSON(c.apiRepoPath(), &info); err != nil {
		return fmt.Errorf("fetching repo metadata: %w", err)
	}
	c.repoInfo = &info

	if strings.EqualFold(commitSHA, clients.HeadSHA) {
		sha, err := c.headSHA(info.DefaultBranch)
		if errors.Is(err, errEmptyRepo) {
			c.emptyRepo = true
			c.commitSHA = ""
			return nil
		}
		if err != nil {
			return fmt.Errorf("resolving default branch: %w", err)
		}
		c.commitSHA = sha
	}
	return nil
}

// headSHA returns the commit a branch points to, or errEmptyRepo when the
// branch does not exist.
func (c *Client) headSHA(branch string) (string, error) {
	var b struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	path := fmt.Sprintf("%s/branches/%s", c.apiRepoPath(), url.PathEscape(branch))
	status, err := c.getJSON(path, &b)
	if err != nil {
		if status == http.StatusNotFound {
			return "", errEmptyRepo
		}
		return "", err
	}
	if b.Commit.ID == "" {
		return "", errEmptyRepo
	}
	return b.Commit.ID, nil
}

// URI returns the repository URI.
func (c *Client) URI() string {
	if c.repo == nil {
		return ""
	}
	return c.repo.URI()
}

// IsArchived reports whether the repository is archived.
func (c *Client) IsArchived() (bool, error) {
	if c.repoInfo == nil {
		return false, nil
	}
	return c.repoInfo.Archived, nil
}

// ListFiles returns repository file paths matching predicate. Files come
// from the archive of the commit resolved at InitRepo, so a push after
// initialization does not change the result.
func (c *Client) ListFiles(predicate func(string) (bool, error)) ([]string, error) {
	root, err := c.ensureSnapshot()
	if err != nil {
		return nil, fmt.Errorf("listing files: %w", err)
	}
	var files []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("computing relative path: %w", err)
		}
		name := filepath.ToSlash(rel)
		ok, err := predicate(name)
		if err != nil {
			return err
		}
		if ok {
			files = append(files, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking files: %w", err)
	}
	sort.Strings(files)
	return files, nil
}

// LocalPath returns the local snapshot of the commit resolved at InitRepo.
// Close removes it.
func (c *Client) LocalPath() (string, error) {
	root, err := c.ensureSnapshot()
	if err != nil {
		return "", err
	}
	return root, nil
}

// GetFileReader returns a reader for the contents of filename in the
// snapshot of the commit resolved at InitRepo.
func (c *Client) GetFileReader(filename string) (io.ReadCloser, error) {
	root, err := c.ensureSnapshot()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", filename, err)
	}
	clean := filepath.Clean(filepath.FromSlash(filename))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return nil, fmt.Errorf("%w: %q", errInvalidFilePath, filename)
	}
	f, err := os.Open(filepath.Join(root, clean))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", filename, err)
	}
	return f, nil
}

// ensureSnapshot extracts the archive of the active commit once and returns
// the directory holding its files.
func (c *Client) ensureSnapshot() (string, error) {
	if c.snapshotDir != "" {
		return c.snapshotDir, nil
	}
	if c.repo == nil {
		return "", errRepoNotInitialized
	}
	dir, err := os.MkdirTemp("", "scorecard-gitea-")
	if err != nil {
		return "", fmt.Errorf("creating local directory: %w", err)
	}
	c.tempDir = dir

	if c.emptyRepo {
		c.snapshotDir = dir
		return dir, nil
	}

	endpoint := fmt.Sprintf("%s/api/v1/repos/%s/%s/archive/%s.tar.gz",
		c.baseURL,
		url.PathEscape(c.repo.owner),
		url.PathEscape(c.repo.repo),
		url.PathEscape(c.ref()),
	)
	resp, err := c.doGet(endpoint)
	if err != nil {
		os.RemoveAll(dir)
		c.tempDir = ""
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		os.RemoveAll(dir)
		c.tempDir = ""
		return "", fmt.Errorf("%w: %d downloading archive", errUnexpectedStatus, resp.StatusCode)
	}
	if err := extractArchive(resp.Body, dir); err != nil {
		os.RemoveAll(dir)
		c.tempDir = ""
		return "", err
	}
	root, err := archiveRoot(dir)
	if err != nil {
		os.RemoveAll(dir)
		c.tempDir = ""
		return "", err
	}
	c.snapshotDir = root
	return root, nil
}

// extractArchive writes the regular files in r to dest. Symbolic and hard
// links are skipped, and entries that escape dest are rejected, so a
// malicious archive cannot write outside it.
func extractArchive(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("reading archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var entries, bytes int64
	top := ""
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading archive: %w", err)
		}
		entries++
		if entries > maxArchiveEntries {
			return fmt.Errorf("%w: more than %d", errArchiveTooManyEntries, maxArchiveEntries)
		}
		bytes += hdr.Size
		if bytes > maxArchiveBytes {
			return fmt.Errorf("%w: more than %d bytes", errArchiveTooLarge, maxArchiveBytes)
		}
		if hdr.Name == "." {
			continue
		}
		target, nextTop, err := validateArchivePath(dest, top, hdr.Name)
		if err != nil {
			return err
		}
		top = nextTop
		remaining := maxArchiveBytes - (bytes - hdr.Size)
		if err := extractArchiveEntry(tr, hdr, target, remaining); err != nil {
			return err
		}
	}
	return nil
}

func validateArchivePath(dest, top, rawName string) (string, string, error) {
	name := filepath.ToSlash(rawName)
	// Gitea archives wrap the tree in one top-level directory; every
	// entry must live under it, so a root-level entry is an escape.
	component := name
	if i := strings.IndexByte(component, '/'); i >= 0 {
		component = component[:i]
	}
	if top == "" {
		top = component
	} else if component != top {
		return "", "", fmt.Errorf("%w: %q outside %q", errArchivePathOutsideTop, name, top)
	}
	if !filepath.IsLocal(rawName) {
		return "", "", fmt.Errorf("%w: %q", errArchiveUnsafePath, rawName)
	}
	target := filepath.Join(dest, filepath.FromSlash(rawName))
	rel, err := filepath.Rel(dest, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) ||
		(rel != top && !strings.HasPrefix(rel, top+string(os.PathSeparator))) {
		return "", "", fmt.Errorf("%w: %q", errArchiveUnsafePath, rawName)
	}
	return target, top, nil
}

func extractArchiveEntry(tr *tar.Reader, hdr *tar.Header, target string, maxBytes int64) error {
	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", hdr.Name, err)
		}
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("creating directory for %s: %w", hdr.Name, err)
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0o777)
		if err != nil {
			return fmt.Errorf("creating %s: %w", hdr.Name, err)
		}
		if _, err := io.Copy(f, io.LimitReader(tr, maxBytes)); err != nil {
			f.Close()
			return fmt.Errorf("writing %s: %w", hdr.Name, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("closing %s: %w", hdr.Name, err)
		}
	case tar.TypeSymlink, tar.TypeLink:
		// Skip links: the local path holds regular files only.
	default:
		// Skip devices, FIFOs, and sockets.
	}
	return nil
}

// archiveRoot returns the directory holding the repository files. Gitea
// archives contain one top-level directory; if they do not, dest is the root.
func archiveRoot(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("reading archive root: %w", err)
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(dir, entries[0].Name()), nil
	}
	return dir, nil
}

// GetBranch returns branch metadata and protection status.
func (c *Client) GetBranch(branch string) (*clients.BranchRef, error) {
	var b apiBranch
	path := fmt.Sprintf("%s/branches/%s", c.apiRepoPath(), url.PathEscape(branch))
	if _, err := c.getJSON(path, &b); err != nil {
		return nil, fmt.Errorf("getting branch %q: %w", branch, err)
	}
	name := b.Name
	protected := b.Protected
	return &clients.BranchRef{
		Name:      &name,
		Protected: &protected,
	}, nil
}

// GetCreatedAt returns the repository creation timestamp.
func (c *Client) GetCreatedAt() (time.Time, error) {
	if c.repoInfo == nil {
		return time.Time{}, nil
	}
	return c.repoInfo.CreatedAt, nil
}

// GetDefaultBranchName returns the repository default branch name.
func (c *Client) GetDefaultBranchName() (string, error) {
	if c.repoInfo == nil {
		return "", nil
	}
	return c.repoInfo.DefaultBranch, nil
}

// GetDefaultBranch returns the default branch reference.
func (c *Client) GetDefaultBranch() (*clients.BranchRef, error) {
	name, err := c.GetDefaultBranchName()
	if err != nil || name == "" {
		return nil, err
	}
	return c.GetBranch(name)
}

// GetOrgRepoClient is not supported for Gitea/Forgejo repositories.
func (c *Client) GetOrgRepoClient(_ context.Context) (clients.RepoClient, error) {
	return nil, clients.ErrUnsupportedFeature
}

// ListCommits returns recent commits on the active ref.
func (c *Client) ListCommits() ([]clients.Commit, error) {
	if c.emptyRepo {
		return nil, nil
	}
	limit := c.commitDepth
	if limit <= 0 {
		limit = defaultCommitDepth
	}
	var raw []apiCommit
	path := fmt.Sprintf("%s/commits?sha=%s&limit=%d", c.apiRepoPath(), url.QueryEscape(c.ref()), limit)
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing commits: %w", err)
	}
	if len(raw) > limit {
		raw = raw[:limit]
	}
	commits := make([]clients.Commit, 0, len(raw))
	for _, item := range raw {
		commits = append(commits, clients.Commit{
			SHA:           item.SHA,
			Message:       item.Commit.Message,
			CommittedDate: item.Commit.Committer.Date,
			Committer: clients.User{
				ID:    item.Author.ID,
				Login: item.Author.Login,
			},
		})
	}
	return commits, nil
}

// ListIssues returns issues for the repository.
func (c *Client) ListIssues() ([]clients.Issue, error) {
	var raw []apiIssue
	path := fmt.Sprintf("%s/issues?state=all&limit=50", c.apiRepoPath())
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing issues: %w", err)
	}
	issues := make([]clients.Issue, 0, len(raw))
	for _, item := range raw {
		createdAt := item.CreatedAt
		issues = append(issues, clients.Issue{
			CreatedAt: &createdAt,
			Author: &clients.User{
				ID:    item.User.ID,
				Login: item.User.Login,
			},
		})
	}
	return issues, nil
}

// ListLicenses is not supported via the Gitea/Forgejo REST API.
func (c *Client) ListLicenses() ([]clients.License, error) {
	return nil, clients.ErrUnsupportedFeature
}

// ListReleases returns releases for the repository.
func (c *Client) ListReleases() ([]clients.Release, error) {
	var raw []apiRelease
	path := fmt.Sprintf("%s/releases", c.apiRepoPath())
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing releases: %w", err)
	}
	releases := make([]clients.Release, 0, len(raw))
	for _, item := range raw {
		assets := make([]clients.ReleaseAsset, 0, len(item.Assets))
		for _, a := range item.Assets {
			assets = append(assets, clients.ReleaseAsset{
				Name: a.Name,
				URL:  a.BrowserDownloadURL,
			})
		}
		releases = append(releases, clients.Release{
			TagName:         item.TagName,
			TargetCommitish: item.Target,
			URL:             item.URL,
			Assets:          assets,
		})
	}
	return releases, nil
}

// IsReleaseImmutable is not supported: Gitea/Forgejo does not expose
// GitHub's immutable releases.
func (c *Client) IsReleaseImmutable(_, _, _ string) (bool, error) {
	return false, clients.ErrUnsupportedFeature
}

// ListContributors is not supported: the Gitea/Forgejo collaborators endpoint
// does not return contribution counts or affiliations.
func (c *Client) ListContributors() ([]clients.User, error) {
	return nil, clients.ErrUnsupportedFeature
}

// ListSuccessfulWorkflowRuns returns successful Forgejo/Gitea Actions workflow runs.
// Filename-specific filtering is not yet supported.
func (c *Client) ListSuccessfulWorkflowRuns(filename string) ([]clients.WorkflowRun, error) {
	if filename != "" {
		return nil, clients.ErrUnsupportedFeature
	}
	var raw apiActionRunsResponse
	_, err := c.getJSON(c.apiRepoPath()+"/actions/runs", &raw)
	if err != nil {
		return nil, fmt.Errorf("listing workflow runs: %w", err)
	}
	runs := make([]clients.WorkflowRun, 0, len(raw.WorkflowRuns))
	for _, r := range raw.WorkflowRuns {
		if strings.EqualFold(r.Status, "completed") && strings.EqualFold(r.Conclusion, "success") {
			runs = append(runs, clients.WorkflowRun{
				URL:     r.URL,
				HeadSHA: &r.HeadSHA,
			})
		}
	}
	return runs, nil
}

// ListCheckRunsForRef is not supported for Gitea/Forgejo repositories.
func (c *Client) ListCheckRunsForRef(_ string) ([]clients.CheckRun, error) {
	return nil, clients.ErrUnsupportedFeature
}

// ListStatuses returns commit statuses for ref.
func (c *Client) ListStatuses(ref string) ([]clients.Status, error) {
	var raw []apiStatus
	path := fmt.Sprintf("%s/commits/%s/statuses", c.apiRepoPath(), url.PathEscape(ref))
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing statuses for %q: %w", ref, err)
	}
	statuses := make([]clients.Status, 0, len(raw))
	for _, s := range raw {
		statuses = append(statuses, clients.Status{
			Context:   s.Context,
			State:     s.Status,
			TargetURL: s.TargetURL,
		})
	}
	return statuses, nil
}

// ListWebhooks is not supported: the Gitea/Forgejo hooks API does not expose
// whether a webhook is configured with an authentication secret.
func (c *Client) ListWebhooks() ([]clients.Webhook, error) {
	return nil, clients.ErrUnsupportedFeature
}

// ListProgrammingLanguages returns languages detected in the repository.
func (c *Client) ListProgrammingLanguages() ([]clients.Language, error) {
	var raw map[string]int
	path := fmt.Sprintf("%s/languages", c.apiRepoPath())
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing languages: %w", err)
	}
	langs := make([]clients.Language, 0, len(raw))
	for name, lines := range raw {
		langs = append(langs, clients.Language{
			Name:     clients.LanguageName(name),
			NumLines: lines,
		})
	}
	return langs, nil
}

// Search is not supported for Gitea/Forgejo repositories.
func (c *Client) Search(_ clients.SearchRequest) (clients.SearchResponse, error) {
	return clients.SearchResponse{}, clients.ErrUnsupportedFeature
}

// SearchCommits is not supported for Gitea/Forgejo repositories.
func (c *Client) SearchCommits(_ clients.SearchCommitsOptions) ([]clients.Commit, error) {
	return nil, clients.ErrUnsupportedFeature
}

// Close releases the client's local snapshot.
func (c *Client) Close() error {
	var err error
	if c.tempDir != "" {
		err = os.RemoveAll(c.tempDir)
		c.tempDir = ""
		c.snapshotDir = ""
	}
	if err != nil {
		return fmt.Errorf("removing local snapshot: %w", err)
	}
	return nil
}
