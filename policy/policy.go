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

package policy

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks"
	"github.com/ossf/scorecard/v5/clients"
	docs "github.com/ossf/scorecard/v5/docs/checks"
	sce "github.com/ossf/scorecard/v5/errors"
)

var (
	errInvalidVersion = errors.New("invalid version")
	errInvalidCheck   = errors.New("invalid check name")
	errInvalidScore   = errors.New("invalid score")
	errInvalidMode    = errors.New("invalid mode")
	errRepeatingCheck = errors.New("check has multiple definitions")
)

var allowedVersions = map[int]bool{1: true}

var modes = map[string]bool{"enforced": true, "disabled": true}

type checkPolicy struct {
	Mode  string `yaml:"mode"`
	Score int    `yaml:"score"`
}

type scorecardPolicy struct {
	Policies map[string]checkPolicy `yaml:"policies"`
	Version  int                    `yaml:"version"`
}

func isAllowedVersion(v int) bool {
	_, exists := allowedVersions[v]
	return exists
}

func modeToProto(m string) CheckPolicy_Mode {
	switch m {
	default:
		panic("will never happen")
	case "enforced":
		return CheckPolicy_ENFORCED
	case "disabled":
		return CheckPolicy_DISABLED
	}
}

// ParseFromFile takes a policy file and returns a `ScorecardPolicy`.
func ParseFromFile(policyFile string) (*ScorecardPolicy, error) {
	if policyFile != "" {
		data, err := os.ReadFile(policyFile)
		if err != nil {
			return nil, sce.WithMessage(sce.ErrScorecardInternal,
				fmt.Sprintf("os.ReadFile: %v", err))
		}

		sp, err := parseFromYAML(data)
		if err != nil {
			return nil,
				sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("spol.ParseFromYAML: %v", err))
		}

		return sp, nil
	}

	return nil, nil
}

// parseFromYAML parses a policy file and returns a `ScorecardPolicy`.
func parseFromYAML(b []byte) (*ScorecardPolicy, error) {
	// Internal golang for unmarshalling the policy file.
	sp := scorecardPolicy{}
	// Protobuf-defined policy (policy.proto and policy.pb.go).
	retPolicy := ScorecardPolicy{Policies: map[string]*CheckPolicy{}}

	err := yaml.Unmarshal(b, &sp)
	if err != nil {
		return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, err.Error())
	}

	if !isAllowedVersion(sp.Version) {
		return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, errInvalidVersion.Error())
	}

	// Set version.
	retPolicy.Version = int32(sp.Version)

	checksFound := make(map[string]bool)
	allChecks := checks.GetAllWithExperimental()
	for n, p := range sp.Policies {
		if _, exists := allChecks[n]; !exists {
			return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("%v: %v", errInvalidCheck.Error(), n))
		}

		_, exists := modes[p.Mode]
		if !exists {
			return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("%v: %v", errInvalidMode.Error(), p.Mode))
		}

		if p.Score < 0 || p.Score > 10 {
			return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("%v: %v", errInvalidScore.Error(), p.Score))
		}

		_, exists = checksFound[n]
		if exists {
			return &retPolicy, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("%v: %v", errRepeatingCheck.Error(), n))
		}
		checksFound[n] = true

		// Add an entry to the policy.
		retPolicy.Policies[n] = &CheckPolicy{
			Score: int32(p.Score),
			Mode:  modeToProto(p.Mode),
		}
	}

	return &retPolicy, nil
}

// SkippedCheck is a selected check that does not support the repository
// type being scanned.
type SkippedCheck struct {
	// Name is the registered check name.
	Name string
	// RepoType is the type of the scanned repository.
	RepoType clients.RepoType
}

// GetEnabled returns the list of enabled checks. Checks that do not support
// repoType are left out; use GetEnabledWithSkipped to learn which.
func GetEnabled(
	sp *ScorecardPolicy,
	argsChecks []string,
	requiredRequestTypes []checker.RequestType,
	repoType clients.RepoType,
) (checker.CheckNameToFnMap, error) {
	enabledChecks, _, err := GetEnabledWithSkipped(sp, argsChecks, requiredRequestTypes, repoType)
	return enabledChecks, err
}

// GetEnabledWithSkipped returns the enabled checks and, sorted by name, the
// selected checks that were not enabled because they do not support repoType.
// Checks that do not support a required request type are not reported.
func GetEnabledWithSkipped(
	sp *ScorecardPolicy,
	argsChecks []string,
	requiredRequestTypes []checker.RequestType,
	repoType clients.RepoType,
) (checker.CheckNameToFnMap, []SkippedCheck, error) {
	// Checks named with --checks must support the required request types;
	// checks from a policy file or the defaults are skipped when they don't.
	explicit := len(argsChecks) != 0
	var candidates []string
	switch {
	case explicit:
		candidates = argsChecks
	case sp != nil:
		for checkName := range sp.GetPolicies() {
			candidates = append(candidates, checkName)
		}
	default:
		for checkName := range checks.GetAll() {
			candidates = append(candidates, checkName)
		}
	}

	repoTypeLookup := buildRepoTypeLookup(repoType)
	enabledChecks := checker.CheckNameToFnMap{}
	skipped := map[string]SkippedCheck{}
	for _, checkName := range candidates {
		if !isSupportedCheck(checkName, requiredRequestTypes) {
			if !explicit {
				continue
			}
			return enabledChecks, nil,
				sce.WithMessage(sce.ErrScorecardInternal,
					fmt.Sprintf("Unsupported RequestType %s by check: %s",
						fmt.Sprint(requiredRequestTypes), checkName))
		}
		if !isSupportedRepoType(repoTypeLookup, checkName, repoType) {
			if name, ok := registeredCheckName(checkName); ok {
				skipped[name] = SkippedCheck{Name: name, RepoType: repoType}
			}
			continue
		}
		if !enableCheck(checkName, &enabledChecks) {
			return enabledChecks, nil,
				sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("invalid check: %s", checkName))
		}
	}

	// If a policy was passed as argument, ensure all checks
	// to run have a corresponding policy.
	if sp != nil && !checksHavePolicies(sp, enabledChecks) {
		return enabledChecks, nil, sce.WithMessage(sce.ErrScorecardInternal, "checks don't have policies")
	}

	return enabledChecks, sortedSkipped(skipped), nil
}

// buildRepoTypeLookup maps lowercased check names to their documented
// repository types. It returns nil when repoType is empty or the
// documentation can't be read, which makes every check supported.
func buildRepoTypeLookup(repoType clients.RepoType) map[string][]string {
	if repoType == "" {
		return nil
	}
	d, err := docs.Read()
	if err != nil {
		return nil
	}
	lookup := make(map[string][]string)
	for _, c := range d.GetChecks() {
		lookup[strings.ToLower(c.GetName())] = c.GetSupportedRepoTypes()
	}
	return lookup
}

func checksHavePolicies(sp *ScorecardPolicy, enabledChecks checker.CheckNameToFnMap) bool {
	for checkName := range enabledChecks {
		_, exists := sp.GetPolicies()[checkName]
		if !exists {
			log.Printf("check %s has no policy declared", checkName)
			return false
		}
	}
	return true
}

func isSupportedCheck(checkName string, requiredRequestTypes []checker.RequestType) bool {
	unsupported := checker.ListUnsupported(
		requiredRequestTypes,
		checks.GetAllWithExperimental()[checkName].SupportedRequestTypes)
	return len(unsupported) == 0
}

// isSupportedRepoType checks if a check supports the given repo type
// using a pre-built lookup map. If the map is nil (docs unavailable or
// repoType empty) or the check is not found, it defaults to supported.
func isSupportedRepoType(repoTypeLookup map[string][]string, checkName string, repoType clients.RepoType) bool {
	if repoTypeLookup == nil {
		return true
	}

	supportedTypes, exists := repoTypeLookup[strings.ToLower(checkName)]
	if !exists {
		return true
	}

	for _, t := range supportedTypes {
		if strings.EqualFold(t, string(repoType)) {
			return true
		}
	}
	return false
}

// Enables checks by name.
func enableCheck(checkName string, enabledChecks *checker.CheckNameToFnMap) bool {
	if enabledChecks != nil {
		for key, checkFn := range checks.GetAllWithExperimental() {
			if strings.EqualFold(key, checkName) {
				(*enabledChecks)[key] = checkFn
				return true
			}
		}
	}
	return false
}

func sortedSkipped(skipped map[string]SkippedCheck) []SkippedCheck {
	if len(skipped) == 0 {
		return nil
	}
	ret := make([]SkippedCheck, 0, len(skipped))
	for _, s := range skipped {
		ret = append(ret, s)
	}
	sort.Slice(ret, func(i, j int) bool { return ret[i].Name < ret[j].Name })
	return ret
}

// registeredCheckName returns the registered name matching checkName
// case-insensitively.
func registeredCheckName(checkName string) (string, bool) {
	for key := range checks.GetAllWithExperimental() {
		if strings.EqualFold(key, checkName) {
			return key, true
		}
	}
	return "", false
}
