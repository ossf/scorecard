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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/ossf/scorecard/v5/clients"
)

var (
	errUnsupportedRepoType = errors.New("unsupported repository type for gitearepo client")
	errUnexpectedStatus    = errors.New("unexpected HTTP status from Gitea/Forgejo API")
)

type apiRepo struct {
	Archived      bool      `json:"archived"`
	DefaultBranch string    `json:"default_branch"`
	CreatedAt     time.Time `json:"created_at"`
}

type apiBranch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
}

type apiTreeResponse struct {
	Tree []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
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
	Number    int64     `json:"number"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	User      struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"user"`
}

type apiRelease struct {
	TagName    string    `json:"tag_name"`
	Target     string    `json:"target_commitish"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	CreatedAt  time.Time `json:"created_at"`
	URL        string    `json:"url"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type apiUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

type apiStatus struct {
	Context     string `json:"context"`
	Status      string `json:"status"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
}

type apiWebhook struct {
	ID     int64 `json:"id"`
	Active bool  `json:"active"`
	Config struct {
		URL         string `json:"url"`
		InsecureSSL string `json:"insecure_ssl"`
	} `json:"config"`
}

type apiActionRunsResponse struct {
	WorkflowRuns []struct {
		URL        string    `json:"html_url"`
		HeadSHA    string    `json:"head_sha"`
		Status     string    `json:"status"`
		Conclusion string    `json:"conclusion"`
		CreatedAt  time.Time `json:"created_at"`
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
	files      []string
}

// CreateGiteaClient creates a new RepoClient for a Gitea, Forgejo, or Codeberg host.
func CreateGiteaClient(ctx context.Context, host string) (clients.RepoClient, error) {
	baseURL := host
	if !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	token := ""
	for _, envKey := range []string{"GITEA_AUTH_TOKEN", "FORGEJO_AUTH_TOKEN", "CODEBERG_AUTH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			token = v
			break
		}
	}

	return &Client{
		ctx:        ctx,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		baseURL:    baseURL,
		token:      token,
	}, nil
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
func (c *Client) InitRepo(repo clients.Repo, commitSHA string, _ int) error {
	r, ok := repo.(*Repo)
	if !ok {
		return fmt.Errorf("%w: %T", errUnsupportedRepoType, repo)
	}
	c.repo = r
	c.commitSHA = commitSHA
	c.files = nil

	var info apiRepo
	if _, err := c.getJSON(c.apiRepoPath(), &info); err != nil {
		return fmt.Errorf("fetching repo metadata: %w", err)
	}
	c.repoInfo = &info
	return nil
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

// ListFiles returns repository file paths matching predicate.
func (c *Client) ListFiles(predicate func(string) (bool, error)) ([]string, error) {
	if c.files == nil {
		var tree apiTreeResponse
		path := fmt.Sprintf("%s/git/trees/%s?recursive=1", c.apiRepoPath(), url.PathEscape(c.ref()))
		if _, err := c.getJSON(path, &tree); err != nil {
			return nil, fmt.Errorf("listing files: %w", err)
		}
		files := make([]string, 0, len(tree.Tree))
		for _, entry := range tree.Tree {
			if entry.Type == "blob" {
				files = append(files, entry.Path)
			}
		}
		c.files = files
	}

	var matched []string
	for _, f := range c.files {
		ok, err := predicate(f)
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, f)
		}
	}
	return matched, nil
}

// LocalPath is not supported for remote Gitea/Forgejo repositories.
func (c *Client) LocalPath() (string, error) {
	return "", clients.ErrUnsupportedFeature
}

// GetFileReader returns a reader for the raw contents of filename at the active ref.
func (c *Client) GetFileReader(filename string) (io.ReadCloser, error) {
	endpoint := fmt.Sprintf("%s%s/raw/%s?ref=%s",
		c.baseURL,
		c.apiRepoPath(),
		url.PathEscape(filename),
		url.QueryEscape(c.ref()),
	)
	resp, err := c.doGet(endpoint)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("%w: %d for %s", errUnexpectedStatus, resp.StatusCode, filename)
	}
	return resp.Body, nil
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
	var raw []apiCommit
	path := fmt.Sprintf("%s/commits?sha=%s", c.apiRepoPath(), url.QueryEscape(c.ref()))
	if _, err := c.getJSON(path, &raw); err != nil {
		return nil, fmt.Errorf("listing commits: %w", err)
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

// IsReleaseImmutable returns false as Gitea/Forgejo does not expose GitHub immutable releases.
func (c *Client) IsReleaseImmutable(_, _, _ string) (bool, error) {
	return false, nil
}

// ListContributors returns repository collaborators/contributors.
func (c *Client) ListContributors() ([]clients.User, error) {
	var raw []apiUser
	path := fmt.Sprintf("%s/collaborators", c.apiRepoPath())
	status, err := c.getJSON(path, &raw)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("listing contributors: %w", err)
	}
	users := make([]clients.User, 0, len(raw))
	for _, u := range raw {
		users = append(users, clients.User{
			ID:    u.ID,
			Login: u.Login,
		})
	}
	return users, nil
}

// ListSuccessfulWorkflowRuns returns successful Forgejo/Gitea Actions workflow runs.
func (c *Client) ListSuccessfulWorkflowRuns(_ string) ([]clients.WorkflowRun, error) {
	var raw apiActionRunsResponse
	path := fmt.Sprintf("%s/actions/runs", c.apiRepoPath())
	status, err := c.getJSON(path, &raw)
	if err != nil {
		if status == http.StatusNotFound || status == http.StatusUnauthorized || status == http.StatusForbidden {
			return nil, nil
		}
		return nil, fmt.Errorf("listing workflow runs: %w", err)
	}
	var runs []clients.WorkflowRun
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
			Context:     s.Context,
			State:       s.Status,
			Description: s.Description,
			TargetURL:   s.TargetURL,
		})
	}
	return statuses, nil
}

// ListWebhooks returns webhooks configured on the repository.
func (c *Client) ListWebhooks() ([]clients.Webhook, error) {
	var raw []apiWebhook
	path := fmt.Sprintf("%s/hooks", c.apiRepoPath())
	status, err := c.getJSON(path, &raw)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("listing webhooks: %w", err)
	}
	hooks := make([]clients.Webhook, 0, len(raw))
	for _, h := range raw {
		hooks = append(hooks, clients.Webhook{
			ID:             h.ID,
			UsesAuthSecret: h.Active,
		})
	}
	return hooks, nil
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

// Close releases client resources.
func (c *Client) Close() error {
	return nil
}
