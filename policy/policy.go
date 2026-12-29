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
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/internal/checksupport"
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
//
// A check supports repoType when its declared status there is runs or runs
// with documented gaps; a check with no status does not. A check that is
// experimental on repoType is enabled when SCORECARD_EXPERIMENTAL is set.
// Without it, the check is left out of the defaults, and a check named with
// --checks or in a policy returns a runtime error saying it is not set. An
// empty repoType enables every check.
func GetEnabledWithSkipped(
	sp *ScorecardPolicy,
	argsChecks []string,
	requiredRequestTypes []checker.RequestType,
	repoType clients.RepoType,
) (checker.CheckNameToFnMap, []SkippedCheck, error) {
	_, experimental := os.LookupEnv(experimentalEnv)
	return getEnabledWithSkipped(sp, argsChecks, requiredRequestTypes, repoType,
		checksupport.Default(), experimental)
}

const experimentalEnv = "SCORECARD_EXPERIMENTAL"

func getEnabledWithSkipped(
	sp *ScorecardPolicy,
	argsChecks []string,
	requiredRequestTypes []checker.RequestType,
	repoType clients.RepoType,
	decl checksupport.Declarations,
	experimental bool,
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
		name, registered := registeredCheckName(checkName)
		action := repoTypeActionFor(decl, repoType, name, registered, experimental, explicit || sp != nil)
		switch action {
		case skipCheck:
			skipped[name] = SkippedCheck{Name: name, RepoType: repoType}
			continue
		case excludeCheck:
			continue
		case runCheck, gateCheck:
		}
		if !enableCheck(checkName, &enabledChecks) {
			return enabledChecks, nil,
				sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("invalid check: %s", checkName))
		}
		if action == gateCheck {
			check := enabledChecks[name]
			check.Fn = experimentalOnRepoType(name, repoType)
			enabledChecks[name] = check
		}
	}

	// If a policy was passed as argument, ensure all checks
	// to run have a corresponding policy.
	if sp != nil && !checksHavePolicies(sp, enabledChecks) {
		return enabledChecks, nil, sce.WithMessage(sce.ErrScorecardInternal, "checks don't have policies")
	}

	return enabledChecks, sortedSkipped(skipped), nil
}

// repoTypeAction is what happens to a selected check on the scanned
// repository type.
type repoTypeAction int

const (
	// runCheck enables the check.
	runCheck repoTypeAction = iota
	// skipCheck leaves the check out and reports it as skipped.
	skipCheck
	// excludeCheck leaves the check out without reporting it.
	excludeCheck
	// gateCheck enables the check with a function that returns a runtime
	// error saying SCORECARD_EXPERIMENTAL is not set.
	gateCheck
)

// repoTypeActionFor decides what happens to the named check on repoType.
// Unregistered checks and an empty repoType are enabled; enabling fails
// later for an unregistered check. byName is true when the check was named
// with --checks or in a policy.
func repoTypeActionFor(
	decl checksupport.Declarations,
	repoType clients.RepoType,
	name string,
	registered, experimental, byName bool,
) repoTypeAction {
	if !registered || repoType == "" {
		return runCheck
	}
	status, declared := decl.Status(repoType, name)
	switch {
	case !declared:
		return skipCheck
	case status.Runs():
		return runCheck
	case status != checksupport.Experimental:
		return skipCheck
	case experimental:
		return runCheck
	case byName:
		return gateCheck
	}
	return excludeCheck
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

// experimentalOnRepoType returns a check function that reports the named
// check as not run because it is experimental on repoType and
// SCORECARD_EXPERIMENTAL is not set.
func experimentalOnRepoType(name string, repoType clients.RepoType) checker.CheckFn {
	return func(c *checker.CheckRequest) checker.CheckResult {
		msg := fmt.Sprintf("%s is not set, not running the %s check, which is experimental on %s",
			experimentalEnv, name, repoType)
		if c.Dlogger != nil {
			c.Dlogger.Warn(&checker.LogMessage{Text: msg})
		}
		return checker.CreateRuntimeErrorResult(name, sce.WithMessage(sce.ErrUnsupportedCheck, msg))
	}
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
