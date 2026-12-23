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

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"sigs.k8s.io/release-utils/version"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/conformance"
	"github.com/ossf/scorecard/v5/internal/conformance/catalog"
	sclog "github.com/ossf/scorecard/v5/log"
	"github.com/ossf/scorecard/v5/options"
	"github.com/ossf/scorecard/v5/pkg/scorecard"
)

const experimentalWarning = "WARNING: conformance mode (--catalog) is experimental. " +
	"Its options and output may change or be removed in a future release."

var errNoMappedProbes = errors.New("no mapped requirement applies to the profile, so there is nothing to evaluate")

// runConformance evaluates the selected catalog release for one repository
// and writes the results. It runs only the probes the release's mappings
// name, and computes no check scores. If the scan fails, it still writes
// results, with each evaluated requirement UNKNOWN, and returns the error.
// The extra options are applied last; tests use them to supply clients.
func runConformance(ctx context.Context, o *options.Options, uri string, extra ...scorecard.Option) error {
	fmt.Fprintln(os.Stderr, experimentalWarning)

	release, err := catalog.Lookup(o.Catalog)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	probes := release.Probes(o.Profile)
	if len(probes) == 0 {
		// scorecard.Run with no probes would run every check instead.
		return fmt.Errorf("%s %s, %s: %w", release.Catalog, release.Version, o.Profile, errNoMappedProbes)
	}

	// Option validation rejects --local in conformance mode: the mapped
	// requirements need branch protection data.
	repo, err := makeRepo(uri)
	if err != nil {
		return err
	}

	opts := []scorecard.Option{
		scorecard.WithLogLevel(sclog.ParseLevel(o.LogLevel)),
		scorecard.WithCommitSHA(o.Commit),
		scorecard.WithCommitDepth(o.CommitDepth),
		scorecard.WithProbes(probes),
	}
	if strings.EqualFold(o.FileMode, options.FileModeGit) {
		opts = append(opts, scorecard.WithFileModeGit())
	}
	opts = append(opts, extra...)

	var report *conformance.Report
	var runErr error
	result, err := scorecard.Run(ctx, repo, opts...)
	if err != nil {
		runErr = fmt.Errorf("run: %w", err)
		report = failedRunReport(repo.URI(), o.Commit, release, o.Profile, err)
	} else {
		report = conformanceReport(&result, release, o.Profile)
	}

	if err := writeResults(o, report); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

// writeResults writes the report to the --output file, or to standard
// output when there is none.
func writeResults(o *options.Options, report *conformance.Report) error {
	if o.ResultsFile == "" {
		return writeConformance(os.Stdout, o.Format, report)
	}
	output, err := os.Create(o.ResultsFile)
	if err != nil {
		return fmt.Errorf("unable to create output file: %w", err)
	}
	fmt.Fprintln(os.Stderr, "Writing results to", o.ResultsFile)
	if err := writeConformance(output, o.Format, report); err != nil {
		output.Close()
		return err
	}
	// A failed close can leave the file truncated.
	if err := output.Close(); err != nil {
		return fmt.Errorf("close output file: %w", err)
	}
	return nil
}

// failedRunReport is the report for a scan that failed, so no requirement
// could be decided: each mapped requirement in the profile is UNKNOWN, and
// its explanation gives the failure. The scan didn't resolve the commit,
// so the report records the requested commit, or none for HEAD.
func failedRunReport(
	repo, commit string,
	release *conformance.Release,
	profile string,
	cause error,
) *conformance.Report {
	if strings.EqualFold(commit, clients.HeadSHA) {
		commit = ""
	}
	explanation := fmt.Sprintf("Could not collect the data to evaluate this requirement (%v).", cause)
	results, notEvaluated := conformance.EvaluateUnknown(release, profile, explanation)
	info := version.GetVersionInfo()
	return &conformance.Report{
		Date:             time.Now(),
		Release:          release,
		Repo:             repo,
		Commit:           commit,
		ScorecardVersion: info.GitVersion,
		ScorecardCommit:  info.GitCommit,
		Profile:          profile,
		Results:          results,
		NotEvaluated:     notEvaluated,
	}
}

// unknownBranch is what Scorecard records as the default branch when the
// platform can't report it.
const unknownBranch = "unknown"

// conformanceReport evaluates the release's mappings for the profile from
// the scan's probe findings.
func conformanceReport(result *scorecard.Result, release *conformance.Release, profile string) *conformance.Report {
	// Scorecard records "unknown" when the platform can't report the
	// default branch, and nothing for an empty repository. Both mean the
	// default branch is unknown, which conformance.Input represents as
	// empty, so a branch actually named "unknown" is never mistaken for it.
	defaultBranch := result.RawResults.Metadata.Metadata["repository.defaultBranch"]
	if defaultBranch == unknownBranch {
		defaultBranch = ""
	}
	in := conformance.Input{
		DefaultBranch: defaultBranch,
		Findings:      result.Findings,
	}
	results, notEvaluated := conformance.Evaluate(release, profile, in)
	return &conformance.Report{
		Date:             result.Date,
		Release:          release,
		Repo:             result.Repo.Name,
		Commit:           result.Repo.CommitSHA,
		ScorecardVersion: result.Scorecard.Version,
		ScorecardCommit:  result.Scorecard.CommitSHA,
		Profile:          profile,
		Results:          results,
		NotEvaluated:     notEvaluated,
	}
}

func writeConformance(w io.Writer, format string, report *conformance.Report) error {
	var err error
	switch format {
	case options.FormatJSON:
		err = report.AsJSON(w)
	case options.FormatGemara:
		err = report.AsGemara(w)
	default:
		// Option validation rejects other formats in conformance mode.
		return fmt.Errorf("format %q: %w", format, errCatalogFormat)
	}
	if err != nil {
		return fmt.Errorf("format results: %w", err)
	}
	return nil
}

var errCatalogFormat = errors.New("conformance mode writes only json or gemara")
