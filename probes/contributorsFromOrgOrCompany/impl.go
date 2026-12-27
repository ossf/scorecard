// Copyright 2023 OpenSSF Scorecard Authors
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

package contributorsFromOrgOrCompany

import (
	"embed"
	"fmt"
	"slices"
	"strings"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/checknames"
	"github.com/ossf/scorecard/v5/internal/probes"
	"github.com/ossf/scorecard/v5/probes/internal/utils/uerror"
)

const (
	minContributionsPerUser = 5
)

func init() {
	probes.MustRegister(Probe, Run, []checknames.CheckName{checknames.Contributors})
}

//go:embed *.yml
var fs embed.FS

const Probe = "contributorsFromOrgOrCompany"

func Run(raw *checker.RawResults) ([]finding.Finding, string, error) {
	if raw == nil {
		return nil, "", fmt.Errorf("%w: raw", uerror.ErrNil)
	}
	var findings []finding.Finding

	users := raw.ContributorsResults.Users

	if len(users) == 0 {
		f, err := finding.NewWith(fs, Probe,
			"Project does not have contributors.", nil,
			finding.OutcomeFalse)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}

		findings = append(findings, *f)
		return findings, Probe, nil
	}

	matchedEntities := matchContributorEntities(users)

	if len(matchedEntities) == 0 {
		f, err := finding.NewWith(fs, Probe,
			"No companies/organizations have contributed to the project.", nil,
			finding.OutcomeFalse)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}

		findings = append(findings, *f)
		return findings, Probe, nil
	}

	for _, e := range matchedEntities {
		f, err := finding.NewWith(fs, Probe,
			fmt.Sprintf("%s contributor org/company found", e), nil,
			finding.OutcomeTrue)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}

		findings = append(findings, *f)
	}

	return findings, Probe, nil
}

type contributor struct {
	entities         map[string]string
	numContributions int
}

// matchContributorEntities computes a maximum bipartite matching between
// qualifying contributors and distinct organizations/companies so each
// contributor can represent at most one organization or company.
func matchContributorEntities(users []clients.User) []string {
	displayNames := make(map[string]string)
	userEntities := buildUserEntities(users, displayNames)

	matchedUser := make(map[string]int)
	for u := range userEntities {
		visited := make(map[string]bool)
		tryMatch(u, userEntities, visited, matchedUser)
	}

	matched := make([]string, 0, len(matchedUser))
	for key := range matchedUser {
		matched = append(matched, displayNames[key])
	}
	slices.Sort(matched)
	return matched
}

func buildUserEntities(users []clients.User, displayNames map[string]string) [][]string {
	var contributors []contributor
	loginIndex := make(map[string]int)

	for i := range users {
		idx := len(contributors)
		if users[i].Login != "" {
			key := strings.ToLower(users[i].Login)
			if existing, ok := loginIndex[key]; ok {
				idx = existing
			} else {
				loginIndex[key] = idx
			}
		}
		if idx == len(contributors) {
			contributors = append(contributors, contributor{
				entities: make(map[string]string),
			})
		}
		contributors[idx].numContributions += users[i].NumContributions
		addUserEntities(&users[i], contributors[idx].entities)
	}

	var userEntities [][]string
	for i := range contributors {
		if contributors[i].numContributions < minContributionsPerUser {
			continue
		}
		if len(contributors[i].entities) == 0 {
			continue
		}
		entities := make([]string, 0, len(contributors[i].entities))
		for key, name := range contributors[i].entities {
			entities = append(entities, key)
			if prev, ok := displayNames[key]; !ok || name < prev {
				displayNames[key] = name
			}
		}
		slices.Sort(entities)
		userEntities = append(userEntities, entities)
	}
	return userEntities
}

func addUserEntities(user *clients.User, entities map[string]string) {
	for i := range user.Organizations {
		addEntity(user.Organizations[i].Login, entities)
	}
	for _, comp := range user.Companies {
		addEntity(comp, entities)
	}
}

func addEntity(name string, entities map[string]string) {
	if name == "" {
		return
	}
	key := strings.ToLower(name)
	if prev, ok := entities[key]; !ok || name < prev {
		entities[key] = name
	}
}

func tryMatch(
	u int,
	userEntities [][]string,
	visited map[string]bool,
	matchedUser map[string]int,
) bool {
	for _, entity := range userEntities[u] {
		if visited[entity] {
			continue
		}
		visited[entity] = true
		prev, ok := matchedUser[entity]
		if !ok || tryMatch(prev, userEntities, visited, matchedUser) {
			matchedUser[entity] = u
			return true
		}
	}
	return false
}
