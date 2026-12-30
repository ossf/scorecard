// Copyright 2022 OpenSSF Scorecard Authors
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

// Package gitlabrepo implements clients.RepoClient for GitLab.
package gitlabrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/go-cleanhttp"
	gitlab "gitlab.com/gitlab-org/api/client-go"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/internal/redirectguard"
)

var (
	_                clients.RepoClient = &Client{}
	errInputRepoType                    = errors.New("input repo should be of type repoURL")
)

type Client struct {
	repourl       *Repo
	repo          *gitlab.Project
	glClient      *gitlab.Client
	contributors  *contributorsHandler
	branches      *branchesHandler
	releases      *releasesHandler
	workflows     *workflowsHandler
	checkruns     *checkrunsHandler
	commits       *commitsHandler
	issues        *issuesHandler
	project       *projectHandler
	statuses      *statusesHandler
	search        *searchHandler
	searchCommits *searchCommitsHandler
	webhook       *webhookHandler
	languages     *languagesHandler
	licenses      *licensesHandler
	tarball       *tarballHandler
	graphql       *graphqlHandler
	ctx           context.Context
	commitDepth   int
}

var errRepoAccess = errors.New("repo inaccessible")

// Raise an error if repository access level is private or disabled.
func checkRepoInaccessible(repo *gitlab.Project) error {
	if repo.RepositoryAccessLevel == gitlab.DisabledAccessControl {
		return fmt.Errorf("%w: %s access level %s",
			errRepoAccess, repo.PathWithNamespace, string(repo.RepositoryAccessLevel),
		)
	}

	return nil
}

// InitRepo sets up the GitLab project in local storage for improving performance and GitLab token usage efficiency.
func (client *Client) InitRepo(inputRepo clients.Repo, commitSHA string, commitDepth int) error {
	glRepo, ok := inputRepo.(*Repo)
	if !ok {
		return fmt.Errorf("%w: %v", errInputRepoType, inputRepo)
	}

	// Sanity check.
	proj := fmt.Sprintf("%s/%s", glRepo.owner, glRepo.project)
	license := true // Get project license information. Used for licenses client.
	repo, _, err := client.glClient.Projects.GetProject(proj, &gitlab.GetProjectOptions{License: &license})
	if err != nil {
		return sce.WithMessage(sce.ErrRepoUnreachable, proj+"\t"+err.Error())
	}

	if err = checkRepoInaccessible(repo); err != nil {
		return sce.WithMessage(sce.ErrRepoUnreachable, err.Error())
	}

	if commitDepth <= 0 {
		client.commitDepth = 30 // default
	} else {
		client.commitDepth = commitDepth
	}
	client.repo = repo
	client.repourl = &Repo{
		scheme:        glRepo.scheme,
		host:          glRepo.host,
		owner:         glRepo.owner,
		project:       glRepo.project,
		projectID:     fmt.Sprint(repo.ID),
		defaultBranch: repo.DefaultBranch,
		commitSHA:     commitSHA,
	}

	if repo.Owner != nil {
		client.repourl.owner = repo.Owner.Username
	}

	if strings.EqualFold(commitSHA, clients.HeadSHA) {
		pinned, err := client.resolveHead(client.repourl.projectID, client.repourl.defaultBranch)
		if err != nil {
			return err
		}
		client.repourl.pinnedSHA = pinned
	}

	// Init contributorsHandler
	client.contributors.init(client.repourl)

	// Init commitsHandler
	client.commits.init(client.repourl, client.commitDepth)

	// Init branchesHandler
	client.branches.init(client.repourl)

	// Init releasesHandler
	client.releases.init(client.repourl)

	// Init issuesHandler
	client.issues.init(client.repourl)

	// Init projectHandler
	client.project.init(client.repourl)

	// Init workflowsHandler
	client.workflows.init(client.repourl)

	// Init checkrunsHandler
	client.checkruns.init(client.repourl)

	// Init statusesHandler
	client.statuses.init(client.repourl)

	// Init searchHandler
	client.search.init(client.repourl)

	// Init searchCommitsHandler
	client.searchCommits.init(client.repourl)

	// Init webhookHandler
	client.webhook.init(client.repourl)

	// Init languagesHandler
	client.languages.init(client.repourl)

	// Init languagesHandler
	client.licenses.init(client.repourl, repo)

	// Init tarballHandler
	client.tarball.init(client.ctx, client.repourl, repo, client.repourl.fileRef())

	// Init graphqlHandler
	client.graphql.init(client.ctx, client.repourl)

	return nil
}

// resolveHead returns the commit the default branch points to, so files
// and the reported commit come from the same commit even if a push lands
// during the scan. A project with no default branch or no commits has
// nothing to pin and returns "" with no error.
func (client *Client) resolveHead(projectID, branch string) (string, error) {
	if branch == "" {
		return "", nil
	}
	b, resp, err := client.glClient.Branches.GetBranch(projectID, branch)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return "", nil
		}
		return "", sce.WithMessage(sce.ErrRepoUnreachable, fmt.Sprintf("resolving HEAD: %v", err))
	}
	if b == nil || b.Commit == nil {
		return "", nil
	}
	return b.Commit.ID, nil
}

func (client *Client) URI() string {
	return fmt.Sprintf("%s/%s/%s", client.repourl.host, client.repourl.owner, client.repourl.project)
}

func (client *Client) LocalPath() (string, error) {
	return client.tarball.getLocalPath()
}

func (client *Client) ListFiles(predicate func(string) (bool, error)) ([]string, error) {
	return client.tarball.listFiles(predicate)
}

func (client *Client) GetFileReader(filename string) (io.ReadCloser, error) {
	return client.tarball.getFile(filename)
}

func (client *Client) ListCommits() ([]clients.Commit, error) {
	// Get commits from REST API
	commitsRaw, err := client.commits.listRawCommits()
	if err != nil {
		return []clients.Commit{}, err
	}

	if len(commitsRaw) < 1 {
		return []clients.Commit{}, nil
	}

	before := latestCommittedDate(commitsRaw)
	// Get merge request details from GraphQL
	// GitLab REST API doesn't provide a way to link Merge Requests and Commits that
	// are within them without making a REST call for each commit (~30 by default)
	// Making 1 GraphQL query to combine the results of 2 REST calls, we avoid this
	// TODO(#3193): Fix the way graphql retrieves merge details to more closely
	// line up with commits from listRawCommits
	mrDetails, err := client.graphql.getMergeRequestsDetail(before)
	if err != nil {
		return []clients.Commit{}, err
	}

	return client.commits.zip(commitsRaw, mrDetails), nil
}

func latestCommittedDate(commits []*gitlab.Commit) *time.Time {
	var latest *time.Time
	for _, commit := range commits {
		if commit.CommittedDate != nil && (latest == nil || commit.CommittedDate.After(*latest)) {
			latest = commit.CommittedDate
		}
	}

	return latest
}

func (client *Client) ListIssues() ([]clients.Issue, error) {
	return client.issues.listIssues()
}

func (client *Client) ListReleases() ([]clients.Release, error) {
	return client.releases.getReleases()
}

func (client *Client) IsReleaseImmutable(owner, repo, tag string) (bool, error) {
	return false, clients.ErrUnsupportedFeature
}

func (client *Client) ListContributors() ([]clients.User, error) {
	return client.contributors.getContributors()
}

func (client *Client) IsArchived() (bool, error) {
	return client.project.isArchived()
}

func (client *Client) GetDefaultBranch() (*clients.BranchRef, error) {
	return client.branches.getDefaultBranch()
}

func (client *Client) GetDefaultBranchName() (string, error) {
	return client.repourl.defaultBranch, nil
}

func (client *Client) GetBranch(branch string) (*clients.BranchRef, error) {
	return client.branches.getBranch(branch)
}

func (client *Client) GetCreatedAt() (time.Time, error) {
	return client.project.getCreatedAt()
}

func (client *Client) GetOrgRepoClient(ctx context.Context) (clients.RepoClient, error) {
	return nil, fmt.Errorf("GetOrgRepoClient (GitLab): %w", clients.ErrUnsupportedFeature)
}

func (client *Client) ListWebhooks() ([]clients.Webhook, error) {
	return client.webhook.listWebhooks()
}

func (client *Client) ListSuccessfulWorkflowRuns(filename string) ([]clients.WorkflowRun, error) {
	return client.workflows.listSuccessfulWorkflowRuns(filename)
}

func (client *Client) ListCheckRunsForRef(ref string) ([]clients.CheckRun, error) {
	return client.checkruns.listCheckRunsForRef(ref)
}

func (client *Client) ListStatuses(ref string) ([]clients.Status, error) {
	return client.statuses.listStatuses(ref)
}

func (client *Client) ListProgrammingLanguages() ([]clients.Language, error) {
	return client.languages.listProgrammingLanguages()
}

// ListLicenses implements RepoClient.ListLicenses.
func (client *Client) ListLicenses() ([]clients.License, error) {
	return client.licenses.listLicenses()
}

func (client *Client) Search(request clients.SearchRequest) (clients.SearchResponse, error) {
	return client.search.search(request)
}

func (client *Client) SearchCommits(request clients.SearchCommitsOptions) ([]clients.Commit, error) {
	return client.searchCommits.search(request)
}

func (client *Client) Close() error {
	return client.tarball.cleanup()
}

func CreateGitlabClient(ctx context.Context, host string) (clients.RepoClient, error) {
	return CreateGitlabClientWithToken(ctx, tokenForHost(host), host)
}

// newHTTPClient returns client-go's default HTTP client behind redirectguard.
// client-go sets PRIVATE-TOKEN on each request, and http.Client copies that
// header when it follows a redirect to another host.
func newHTTPClient() *http.Client {
	c := cleanhttp.DefaultPooledClient()
	c.Transport = redirectguard.New(c.Transport)
	return c
}

func CreateGitlabClientWithToken(ctx context.Context, token, host string) (clients.RepoClient, error) {
	c, err := newClient(ctx, token, "https://"+host)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// newClient returns a client whose API requests go to the GitLab instance
// at baseURL, such as https://gitlab.com.
func newClient(ctx context.Context, token, baseURL string) (*Client, error) {
	client, err := gitlab.NewClient(token, gitlab.WithBaseURL(baseURL), gitlab.WithHTTPClient(newHTTPClient()))
	if err != nil {
		return nil, fmt.Errorf("could not create gitlab client with error: %w", err)
	}

	return &Client{
		ctx:      ctx,
		glClient: client,
		contributors: &contributorsHandler{
			glClient: client,
		},
		branches: &branchesHandler{
			glClient: client,
		},
		releases: &releasesHandler{
			glClient: client,
		},
		workflows: &workflowsHandler{
			glClient: client,
		},
		checkruns: &checkrunsHandler{
			glClient: client,
		},
		commits: &commitsHandler{
			glClient: client,
		},
		issues: &issuesHandler{
			glClient: client,
		},
		project: &projectHandler{
			glClient: client,
		},
		statuses: &statusesHandler{
			glClient: client,
		},
		search: &searchHandler{
			glClient: client,
		},
		searchCommits: &searchCommitsHandler{
			glClient: client,
		},
		webhook: &webhookHandler{
			glClient: client,
		},
		languages: &languagesHandler{
			glClient: client,
		},
		licenses: &licensesHandler{},
		tarball:  &tarballHandler{},
		graphql:  &graphqlHandler{},
	}, nil
}

// TODO(#2266): implement CreateOssFuzzRepoClient.
func CreateOssFuzzRepoClient(ctx context.Context, logger *log.Logger) (clients.RepoClient, error) {
	return nil, fmt.Errorf("%w, oss fuzz currently only supported for github repos", clients.ErrUnsupportedFeature)
}
