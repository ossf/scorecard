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

package raw

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/ossf/scorecard/v5/checker"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/finding"
)

var (
	// supportedShells is the list of shells that are supported by mvdan.cc/sh/v3/syntax.
	supportedShells = []string{
		"sh", "bash", "mksh",
	}
	// otherShells are not supported by our parser.
	otherShells = []string{
		"dash", "ksh",
	}
	shellNames         = append(supportedShells, otherShells...)
	pythonInterpreters = []string{"python", "python3", "python2.7"}
	shellInterpreters  = append([]string{"exec", "su"}, shellNames...)
	otherInterpreters  = []string{"perl", "ruby", "php", "node", "nodejs", "java"}
	dotnetInterpreters = []string{"dotnet", "nuget"}
	interpreters       = append(dotnetInterpreters, append(otherInterpreters,
		append(shellInterpreters, append(shellNames, pythonInterpreters...)...)...)...)
)

// Note: aws is handled separately because it uses different
// cli options.
var downloadUtils = []string{
	"curl", "wget", "gsutil",
}

var gitCommitHashRegex = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)

func isBinaryName(expected, name string) bool {
	return strings.EqualFold(path.Base(name), expected)
}

func isExecuteFile(cmd []string, fn string) bool {
	if len(cmd) == 0 {
		return false
	}

	return strings.EqualFold(filepath.Clean(cmd[0]), filepath.Clean(fn))
}

// see https://serverfault.com/questions/226386/wget-a-script-and-run-it/890417.
func isDownloadUtility(cmd []string) bool {
	if len(cmd) == 0 {
		return false
	}
	// Note: we won't be catching those if developers have re-named
	// the utility.
	// Note: wget -O - <website>, but we don't check for that explicitly.
	for _, b := range downloadUtils {
		if isBinaryName(b, cmd[0]) {
			return true
		}
	}

	// aws s3api get-object.
	// https://docs.aws.amazon.com/AmazonS3/latest/userguide/download-objects.html.
	if isBinaryName("aws", cmd[0]) {
		if len(cmd) >= 3 && strings.EqualFold("s3api", cmd[1]) && strings.EqualFold("get-object", cmd[2]) {
			return true
		}
	}
	return false
}

func getWgetOutputFile(cmd []string) (pathfn string, ok bool, err error) {
	if isBinaryName("wget", cmd[0]) {
		for i := 1; i < len(cmd)-1; i++ {
			// Find -O output, or use the basename from url.
			if strings.EqualFold(cmd[i], "-O") {
				return cmd[i+1], true, nil
			}
		}

		// Could not find -O option, use the url's name instead.
		for i := 1; i < len(cmd); i++ {
			if !strings.HasPrefix(cmd[i], "http") {
				continue
			}

			u, err := url.Parse(cmd[i])
			if err != nil {
				return "", false, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse: %v", err))
			}
			return path.Base(u.Path), true, nil
		}
	}
	return "", false, nil
}

func getGsutilOutputFile(cmd []string) (pathfn string, ok bool, err error) {
	if isBinaryName("gsutil", cmd[0]) {
		for i := 1; i < len(cmd)-1; i++ {
			if !strings.HasPrefix(cmd[i], "gs://") {
				continue
			}
			pathfn := cmd[i+1]
			if filepath.Clean(filepath.Dir(pathfn)) == filepath.Clean(pathfn) {
				// Directory.
				u, err := url.Parse(cmd[i])
				if err != nil {
					return "", false, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse: %v", err))
				}
				return filepath.Join(filepath.Dir(pathfn), path.Base(u.Path)), true, nil
			}

			// File provided.
			return pathfn, true, nil
		}
	}
	return "", false, nil
}

func getAWSOutputFile(cmd []string) (pathfn string, ok bool, err error) {
	// https://docs.aws.amazon.com/AmazonS3/latest/userguide/download-objects.html.
	if isBinaryName("aws", cmd[0]) {
		if len(cmd) < 3 || !strings.EqualFold("s3api", cmd[1]) || !strings.EqualFold("get-object", cmd[2]) {
			return "", false, nil
		}

		// Just take the last 2 arguments.
		ifile := cmd[len(cmd)-2]
		ofile := cmd[len(cmd)-1]
		if filepath.Clean(filepath.Dir(ofile)) == filepath.Clean(ofile) {
			u, err := url.Parse(ifile)
			if err != nil {
				return "", false, sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse: %v", err))
			}
			return filepath.Join(filepath.Dir(ofile), path.Base(u.Path)), true, nil
		}

		// File provided.
		return ofile, true, nil
	}
	return "", false, nil
}

func getOutputFile(cmd []string) (pathfn string, ok bool, err error) {
	if len(cmd) == 0 {
		return "", false, nil
	}

	// Wget.
	fn, b, err := getWgetOutputFile(cmd)
	if err != nil || b {
		return fn, b, err
	}

	// Gsutil.
	fn, b, err = getGsutilOutputFile(cmd)
	if err != nil || b {
		return fn, b, err
	}

	// Aws.
	fn, b, err = getAWSOutputFile(cmd)
	if err != nil || b {
		return fn, b, err
	}

	// TODO(laurent): add other cloud services' utilities
	return "", false, nil
}

func isInterpreter(cmd []string) bool {
	if len(cmd) == 0 {
		return false
	}

	for _, b := range interpreters {
		if isBinaryName(b, cmd[0]) {
			return true
		}
	}
	return false
}

func isShellInterpreterOrCommand(cmd []string) bool {
	if len(cmd) == 0 {
		return false
	}

	if isPythonCommand(cmd) {
		return false
	}

	for _, b := range otherInterpreters {
		if isBinaryName(b, cmd[0]) {
			return false
		}
	}
	return true
}

func extractInterpreterAndCommand(cmd []string) (string, bool) {
	if len(cmd) == 0 {
		return "", false
	}

	for _, b := range interpreters {
		if isCommand(cmd, b) {
			return b, true
		}
	}
	return "", false
}

func isInterpreterWithFile(cmd []string, fn string) bool {
	if len(cmd) == 0 {
		return false
	}

	for _, b := range interpreters {
		if !isBinaryName(b, cmd[0]) {
			continue
		}
		for _, arg := range cmd[1:] {
			if strings.EqualFold(filepath.Clean(arg), filepath.Clean(fn)) {
				return true
			}
		}
	}
	return false
}

func extractCommand(cmd interface{}) ([]string, bool) {
	c, ok := cmd.(*syntax.CallExpr)
	if !ok {
		return nil, ok
	}
	var ret []string
	for _, w := range c.Args {
		if len(w.Parts) != 1 {
			continue
		}
		switch v := w.Parts[0].(type) {
		default:
			continue
		case *syntax.SglQuoted:
			ret = append(ret, "'"+v.Value+"'")
		case *syntax.DblQuoted:
			if len(v.Parts) != 1 {
				continue
			}
			lit, ok := v.Parts[0].(*syntax.Lit)
			if ok {
				ret = append(ret, "\""+lit.Value+"\"")
			}
		case *syntax.Lit:
			if !strings.EqualFold(v.Value, "sudo") {
				ret = append(ret, v.Value)
			}
		}
	}

	return ret, true
}

func getLine(startLine, endLine uint, node syntax.Node) (uint, uint) {
	// endLine of 0 means it's unknown, in which case we re-use the startLine.
	if endLine >= startLine {
		return startLine + node.Pos().Line(),
			endLine + node.Pos().Line()
	}
	return startLine + node.Pos().Line(),
		startLine + node.Pos().Line()
}

func hasUnpinnedURLs(cmd []string) bool {
	var urls []*url.URL

	// Extract any URLs passed to the download utility
	for _, s := range cmd {
		// Strip surrounding quotes that may have been added by extractCommand
		cleanArg := s
		if (strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'")) ||
			(strings.HasPrefix(s, "\"") && strings.HasSuffix(s, "\"")) {
			cleanArg = s[1 : len(s)-1]
		}

		u, err := url.ParseRequestURI(cleanArg)
		if err == nil {
			urls = append(urls, u)
		}
	}

	// Look for any URLs which are pinned to a GitHub SHA
	var pinned []*url.URL
	for _, u := range urls {
		// Look for a URL of the form: https://raw.githubusercontent.com/{owner}/{repo}/{ref}/{path}
		if u.Scheme == "https" && u.Host == "raw.githubusercontent.com" {
			segments := strings.Split(u.Path, "/")
			if len(segments) > 4 && gitCommitHashRegex.MatchString(segments[3]) {
				pinned = append(pinned, u)
			}
		}
	}

	if len(pinned) > 0 && len(urls) == len(pinned) {
		return false
	}

	return true
}

func collectFetchPipeExecute(startLine, endLine uint, node syntax.Node, cmd, pathfn string,
	r *checker.PinningDependenciesData,
) {
	// BinaryCmd {Op=|, X=CallExpr{Args={curl, -s, url}}, Y=CallExpr{Args={bash,}}}.
	bc, ok := node.(*syntax.BinaryCmd)
	if !ok {
		return
	}

	// Look for the pipe operator.
	if !strings.EqualFold(bc.Op.String(), "|") {
		return
	}

	leftStmt, ok := extractCommand(bc.X.Cmd)
	if !ok {
		return
	}
	rightStmt, ok := extractCommand(bc.Y.Cmd)
	if !ok {
		return
	}

	if !isDownloadUtility(leftStmt) {
		return
	}

	if !isInterpreter(rightStmt) {
		return
	}

	if !hasUnpinnedURLs(leftStmt) {
		return
	}

	startLine, endLine = getLine(startLine, endLine, node)

	r.Dependencies = append(r.Dependencies,
		checker.Dependency{
			Location: &checker.File{
				Path:      pathfn,
				Type:      finding.FileTypeSource,
				Offset:    startLine,
				EndOffset: endLine,
				Snippet:   cmd,
			},
			Pinned: asBoolPointer(false),
			Type:   checker.DependencyUseTypeDownloadThenRun,
		},
	)
}

func getRedirectFile(red []*syntax.Redirect) (string, bool) {
	if len(red) == 0 {
		return "", false
	}
	for _, r := range red {
		if !strings.EqualFold(r.Op.String(), ">") {
			continue
		}

		if len(r.Word.Parts) != 1 {
			continue
		}

		lit, ok := r.Word.Parts[0].(*syntax.Lit)
		if ok {
			return lit.Value, true
		}
	}
	return "", false
}

func collectExecuteFiles(startLine, endLine uint, node syntax.Node, cmd, pathfn string, files map[string]bool,
	r *checker.PinningDependenciesData,
) {
	ce, ok := node.(*syntax.CallExpr)
	if !ok {
		return
	}

	c, ok := extractCommand(ce)
	if !ok {
		return
	}

	startLine, endLine = getLine(startLine, endLine, node)
	for fn := range files {
		if isInterpreterWithFile(c, fn) || isExecuteFile(c, fn) {
			r.Dependencies = append(r.Dependencies,
				checker.Dependency{
					Location: &checker.File{
						Path:      pathfn,
						Type:      finding.FileTypeSource,
						Offset:    startLine,
						EndOffset: endLine,
						Snippet:   cmd,
					},
					Pinned: asBoolPointer(false),
					Type:   checker.DependencyUseTypeDownloadThenRun,
				},
			)
		}
	}
}

// Npm install docs are here.
// https://docs.npmjs.com/cli/v7/commands/npm-install
func isNpmDownload(cmd []string) bool {
	if !isBinaryName("npm", cmd[0]) {
		return false
	}

	for i := 1; i < len(cmd); i++ {
		// Search for get/install/update commands.
		if strings.EqualFold(cmd[i], "install") ||
			strings.EqualFold(cmd[i], "i") ||
			strings.EqualFold(cmd[i], "install-test") ||
			strings.EqualFold(cmd[i], "update") ||
			strings.EqualFold(cmd[i], "ci") {
			return true
		}
	}
	return false
}

// npmFlagsWithValue lists npm options that take their value as a separate
// argument, so the argument following the flag must not be treated as a
// package name.
var npmFlagsWithValue = map[string]bool{
	"--access":                true,
	"--audit-level":           true,
	"--before":                true,
	"--cache":                 true,
	"--cafile":                true,
	"--cert":                  true,
	"--cpu":                   true,
	"--depth":                 true,
	"--globalconfig":          true,
	"--https-proxy":           true,
	"--include":               true,
	"--install-strategy":      true,
	"--key":                   true,
	"--libc":                  true,
	"--location":              true,
	"--lockfile-version":      true,
	"--loglevel":              true,
	"--logs-dir":              true,
	"--node-options":          true,
	"--noproxy":               true,
	"--omit":                  true,
	"--os":                    true,
	"--otp":                   true,
	"--prefix":                true,
	"--preid":                 true,
	"--proxy":                 true,
	"--registry":              true,
	"--replace-registry-host": true,
	"--save-prefix":           true,
	"--scope":                 true,
	"--script-shell":          true,
	"--searchexclude":         true,
	"--searchlimit":           true,
	"--searchopts":            true,
	"--searchstaleness":       true,
	"--shell":                 true,
	"--tag":                   true,
	"--umask":                 true,
	"--user":                  true,
	"--userconfig":            true,
	"--viewer":                true,
	"--workspace":             true,
	"-w":                      true,
}

// npmFlagConsumesNextArg reports whether arg is an npm flag whose value is the
// following argument. Values passed inline with "=" do not consume the next
// argument.
func npmFlagConsumesNextArg(arg string, next string) bool {
	if !strings.HasPrefix(arg, "-") || strings.Contains(arg, "=") {
		return false
	}
	return npmFlagsWithValue[arg] && next != ""
}

func isNpmPackageArg(arg string) bool {
	// Check if the package is of any of the following formats:
	// https://docs.npmjs.com/about-packages-and-modules#npm-package-git-url-formats
	if !strings.HasPrefix(arg, "github:") &&
		!strings.HasPrefix(arg, "git://") &&
		!strings.HasPrefix(arg, "git+http://") &&
		!strings.HasPrefix(arg, "git+https://") {
		return false
	}
	// We expect the URL to only have 1 #, but we can check whether it
	// has more and is invalid.
	parts := strings.SplitN(arg, "#", 5)
	return len(parts) == 2 && gitCommitHashRegex.MatchString(parts[1])
}

func isNpmUnpinnedDownload(cmd []string) bool {
	subcommandIndex := -1
	for i := 1; i < len(cmd); i++ {
		arg := cmd[i]
		if strings.HasPrefix(arg, "-") {
			if i+1 < len(cmd) && npmFlagConsumesNextArg(arg, cmd[i+1]) {
				i++
			}
			continue
		}
		if strings.EqualFold(arg, "install") ||
			strings.EqualFold(arg, "i") ||
			strings.EqualFold(arg, "install-test") ||
			strings.EqualFold(arg, "update") ||
			strings.EqualFold(arg, "ci") {
			subcommandIndex = i
			break
		}
	}
	if subcommandIndex == -1 {
		return true
	}

	// `npm ci` verifies all hashes from the lockfile. Anywhere else, "ci" is
	// a registry package name rather than the subcommand.
	if strings.EqualFold(cmd[subcommandIndex], "ci") {
		return false
	}

	// Every package installed by an install-style subcommand must be pinned.
	// A single registry package makes the whole command unpinned, even when
	// another argument is a git URL pinned to a commit hash.
	sawPackage := false
	for i := subcommandIndex + 1; i < len(cmd); i++ {
		arg := cmd[i]
		if arg == "--" {
			for _, packageArg := range cmd[i+1:] {
				sawPackage = true
				if !isNpmPackageArg(packageArg) {
					return true
				}
			}
			break
		}
		if strings.HasPrefix(arg, "-") {
			if i+1 < len(cmd) && npmFlagConsumesNextArg(arg, cmd[i+1]) {
				i++
			}
			continue
		}
		sawPackage = true
		if !isNpmPackageArg(arg) {
			return true
		}
	}
	return !sawPackage
}

func isGoDownload(cmd []string) bool {
	// `Go install` will automatically look up the
	// go.mod and go.sum, so we don't flag it.
	if len(cmd) <= 2 {
		return false
	}

	return isBinaryName("go", cmd[0]) && slices.Contains([]string{"get", "install"}, cmd[1])
}

func isGoUnpinnedDownload(cmd []string) bool {
	insecure := false
	hashRegex := regexp.MustCompile("^[A-Fa-f0-9]{40,}$")
	semverRegex := regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z-.]+)?(\+[0-9A-Za-z-.]+)?$`)

	for i := 1; i < len(cmd)-1; i++ {
		// Skip all flags
		// TODO skip other build flags which might take arguments
		for i < len(cmd)-1 && slices.Contains([]string{"-d", "-f", "-t", "-u", "-v", "-fix", "-insecure"}, cmd[i+1]) {
			// Record the flag -insecure
			if cmd[i+1] == "-insecure" {
				insecure = true
			}
			i++
		}

		if i+1 >= len(cmd) {
			// this is case go get -d -v
			return false
		}
		// TODO check more than one package
		pkg := cmd[i+1]
		// Consider strings that are not URLs as local folders
		// which are pinned.
		regex := regexp.MustCompile(`\w+\.\w+/\w+`)
		if !regex.MatchString(pkg) {
			return false
		}
		// Verify pkg = name@hash
		parts := strings.Split(pkg, "@")

		if len(parts) != 2 {
			continue
		}
		version := parts[1]
		/*
			"none" is special. It removes a dependency. Hashes are always okay. Full semantic versions are okay
			as long as "-insecure" is not passed.
		*/
		if version == "none" || hashRegex.MatchString(version) || (!insecure && semverRegex.MatchString(version)) {
			return false
		}
	}

	return true
}

func isPipInstall(cmd []string) bool {
	if len(cmd) < 2 {
		return false
	}

	return (isBinaryName("pip", cmd[0]) || isBinaryName("pip3", cmd[0])) && strings.EqualFold(cmd[1], "install")
}

func isPinnedEditableSource(pkgSource string) bool {
	regexRemoteSource := regexp.MustCompile(`^(git|svn|hg|bzr).+$`)
	// Is from local source
	if !regexRemoteSource.MatchString(pkgSource) {
		return true
	}
	// Is VCS install from Git and it's pinned
	// https://pip.pypa.io/en/latest/topics/vcs-support/#vcs-support
	regexGitSource := regexp.MustCompile(`^git(\+(https?|ssh|git))?\:\/\/.*(.git)?@[a-fA-F0-9]{40}(#egg=.*)?$`)
	return regexGitSource.MatchString(pkgSource)
	// Disclaimer: We are not handling if Subversion (svn),
	// Mercurial (hg) or Bazaar (bzr) remote sources are pinned
	// because they are not common on GitHub repos
}

func isFlag(cmd string) bool {
	regexFlag := regexp.MustCompile(`^(\-\-?\w+)+$`)
	return regexFlag.MatchString(cmd)
}

func isUnpinnedPipInstall(cmd []string) bool {
	hasNoDeps := false
	isEditableInstall := false
	isPinnedEditableInstall := true
	hasRequireHashes := false
	hasAdditionalArgs := false
	hasWheel := false
	for i := 2; i < len(cmd); i++ {
		// Require --no-deps to not install the dependencies when doing editable install
		// because we can't verify if dependencies are pinned
		// https://pip.pypa.io/en/stable/topics/secure-installs/#do-not-use-setuptools-directly
		// https://github.com/pypa/pip/issues/4995
		if strings.EqualFold(cmd[i], "--no-deps") {
			hasNoDeps = true
			continue
		}

		// https://pip.pypa.io/en/stable/cli/pip_install/#cmdoption-e
		if slices.Contains([]string{"-e", "--editable"}, cmd[i]) {
			isEditableInstall = true
			continue
		}

		// https://github.com/ossf/scorecard/issues/1306#issuecomment-974539197.
		if strings.EqualFold(cmd[i], "--require-hashes") {
			hasRequireHashes = true
			break
		}

		// Catch not handled flags, otherwise is package
		if isFlag(cmd[i]) {
			continue
		}

		// Wheel package
		// Exclude *.whl as they're mostly used
		// for tests. See https://github.com/ossf/scorecard/pull/611.
		if strings.HasSuffix(cmd[i], ".whl") {
			// We continue because a command may contain
			// multiple packages to install, not just `.whl` files.
			hasWheel = true
			continue
		}

		// Editable install package source
		if isEditableInstall {
			isPinned := isPinnedEditableSource(cmd[i])
			if !isPinned {
				isPinnedEditableInstall = false
			}
			continue
		}

		hasAdditionalArgs = true
	}

	// --require-hashes and -e flags cannot be used together in pip install
	// -e and *.whl package cannot be used together in pip install

	// If is editable install, it's secure if package is from local source
	// or from remote (VCS install) pinned by hash, and if dependencies are
	// not installed.
	// Example: `pip install --no-deps -e git+https://git.repo/some_pkg.git@da39a3ee5e6b4b0d3255bfef95601890afd80709`
	if isEditableInstall {
		return !hasNoDeps || !isPinnedEditableInstall
	}

	// If hashes are required, it's pinned.
	if hasRequireHashes {
		return false
	}

	// With additional arguments, it's unpinned.
	// Example: `pip install bla.whl pkg1`
	if hasAdditionalArgs {
		return true
	}

	// No additional arguments and hashes are not required.
	// The only pinned command is `pip install *.whl`
	if hasWheel {
		return false
	}

	// Any other form of install is unpinned,
	// e.g. `pip install`.
	return true
}

func isPythonCommand(cmd []string) bool {
	for _, pi := range pythonInterpreters {
		if isBinaryName(pi, cmd[0]) {
			return true
		}
	}
	return false
}

func extractPipCommand(cmd []string) ([]string, bool) {
	if len(cmd) == 0 {
		return nil, false
	}

	for i := 1; i < len(cmd); i++ {
		// Search for pip module.
		if strings.EqualFold(cmd[i], "-m") &&
			i < len(cmd)-1 &&
			strings.EqualFold(cmd[i+1], "pip") {
			return cmd[i+1:], true
		}
	}
	return nil, false
}

func isPythonPipInstall(cmd []string) bool {
	if !isPythonCommand(cmd) {
		return false
	}

	pipCommand, ok := extractPipCommand(cmd)
	if !ok {
		return false
	}

	return isPipInstall(pipCommand)
}

func isUnpinnedPythonPipInstall(cmd []string) bool {
	pipCommand, _ := extractPipCommand(cmd)
	return isUnpinnedPipInstall(pipCommand)
}

func isPipDownload(cmd []string) bool {
	return isPipInstall(cmd) || isPythonPipInstall(cmd)
}

func isPipUnpinnedDownload(cmd []string) bool {
	if isPipInstall(cmd) && isUnpinnedPipInstall(cmd) {
		return true
	}

	if isPythonPipInstall(cmd) && isUnpinnedPythonPipInstall(cmd) {
		return true
	}

	return false
}

func isChocoDownload(cmd []string) bool {
	// Install command is in the form 'choco install ...'
	if len(cmd) < 2 {
		return false
	}

	return (isBinaryName("choco", cmd[0]) || isBinaryName("choco.exe", cmd[0])) && strings.EqualFold(cmd[1], "install")
}

func isChocoUnpinnedDownload(cmd []string) bool {
	// If this is an install command, then some variant of requirechecksum must be present.
	for i := 2; i < len(cmd); i++ {
		parts := strings.Split(cmd[i], "=")
		if len(parts) == 0 {
			continue
		}

		str := parts[0]

		if strings.EqualFold(str, "--requirechecksum") ||
			strings.EqualFold(str, "--requirechecksums") ||
			strings.EqualFold(str, "--require-checksums") {
			return false
		}
	}

	return true
}

func isNugetCliInstall(cmd []string) bool {
	// looking for command of type nuget install ...
	if len(cmd) < 2 {
		return false
	}

	// Search for nuget install commands.
	return (isBinaryName("nuget", cmd[0]) || isBinaryName("nuget.exe", cmd[0])) && strings.EqualFold(cmd[1], "install")
}

func isUnpinnedNugetCliInstall(cmd []string) bool {
	// Assume installing a project with PackageReference (with versions)
	// or packages.config at the root of command
	if len(cmd) == 2 {
		return false
	}

	// Assume that the script is installing from a packages.config file (with versions)
	// package.config schema has required version field
	// https://learn.microsoft.com/en-us/nuget/reference/packages-config#schema
	// and Nuget follows Semantic Versioning 2.0.0 (versions are immutable)
	// https://learn.microsoft.com/en-us/nuget/concepts/package-versioning#semantic-versioning-200
	if strings.HasSuffix(cmd[2], "packages.config") {
		return false
	}

	unpinnedDependency := true
	for i := 2; i < len(cmd); i++ {
		// look for version flag
		if strings.EqualFold(cmd[i], "-Version") {
			unpinnedDependency = false
			break
		}
	}

	return unpinnedDependency
}

func isDotNetCliAdd(cmd []string) bool {
	// Search for command of type dotnet add <PROJECT> package <PACKAGE_NAME>
	if len(cmd) < 4 {
		return false
	}
	// Search for dotnet add [PROJECT] package <PACKAGE_NAME>
	// where package command can be either the second or the third word
	return (isBinaryName("dotnet", cmd[0]) || isBinaryName("dotnet.exe", cmd[0])) &&
		strings.EqualFold(cmd[1], "add") &&
		(strings.EqualFold(cmd[2], "package") || strings.EqualFold(cmd[3], "package"))
}

func isUnpinnedDotNetCliAdd(cmd []string) bool {
	unpinnedDependency := true
	for i := 3; i < len(cmd); i++ {
		// look for version flag
		// https://learn.microsoft.com/en-us/dotnet/core/tools/dotnet-add-package
		if strings.EqualFold(cmd[i], "-v") || strings.EqualFold(cmd[i], "--version") {
			unpinnedDependency = false
			break
		}
	}
	return unpinnedDependency
}

func isNuget(cmd []string) bool {
	return isDotNetCliAdd(cmd) ||
		isNugetCliInstall(cmd) ||
		isDotNetCliRestore(cmd) ||
		isNugetCliRestore(cmd) ||
		isMsBuildRestore(cmd)
}

func isNugetUnpinned(cmd []string) bool {
	if isDotNetCliAdd(cmd) && isUnpinnedDotNetCliAdd(cmd) {
		return true
	}

	if isNugetCliInstall(cmd) && isUnpinnedNugetCliInstall(cmd) {
		return true
	}

	if isDotNetCliRestore(cmd) && isUnpinnedDotNetCliRestore(cmd) {
		return true
	}

	if isNugetCliRestore(cmd) && isUnpinnedNugetCliRestore(cmd) {
		return true
	}

	if isMsBuildRestore(cmd) && isUnpinnedMsBuildCliRestore(cmd) {
		return true
	}

	return false
}

func isNugetCliRestore(cmd []string) bool {
	// Search for command of type nuget restore
	if len(cmd) < 2 {
		return false
	}
	// Search for nuget restore
	return (isBinaryName("nuget", cmd[0]) || isBinaryName("nuget.exe", cmd[0])) &&
		strings.EqualFold(cmd[1], "restore")
}

func isDotNetCliRestore(cmd []string) bool {
	// Search for command of type dotnet restore
	if len(cmd) < 2 {
		return false
	}
	// Search for dotnet restore
	return (isBinaryName("dotnet", cmd[0]) || isBinaryName("dotnet.exe", cmd[0])) &&
		strings.EqualFold(cmd[1], "restore")
}

func isMsBuildRestore(cmd []string) bool {
	// Search for command of type msbuild /t:restore
	if len(cmd) < 2 {
		return false
	}
	// Search for msbuild /t:restore
	if isBinaryName("msbuild", cmd[0]) || isBinaryName("msbuild.exe", cmd[0]) {
		for i := 1; i < len(cmd); i++ {
			// look for /t:restore flag
			if strings.EqualFold(cmd[i], "/t:restore") {
				return true
			}
		}
	}
	return false
}

func isUnpinnedNugetCliRestore(cmd []string) bool {
	unpinnedDependency := true
	for i := 2; i < len(cmd); i++ {
		// look for LockedMode flag
		// https://learn.microsoft.com/en-us/nuget/reference/cli-reference/cli-ref-restore
		if strings.EqualFold(cmd[i], "-LockedMode") {
			unpinnedDependency = false
			break
		}
	}
	return unpinnedDependency
}

func isUnpinnedDotNetCliRestore(cmd []string) bool {
	unpinnedDependency := true
	for i := 2; i < len(cmd); i++ {
		// look for locked-mode flag
		// https://learn.microsoft.com/en-us/dotnet/core/tools/dotnet-restore
		if strings.EqualFold(cmd[i], "--locked-mode") {
			unpinnedDependency = false
			break
		}
	}
	return unpinnedDependency
}

func isUnpinnedMsBuildCliRestore(cmd []string) bool {
	unpinnedDependency := true
	for i := 2; i < len(cmd); i++ {
		// look for /p:RestoreLockedMode=true
		// https://learn.microsoft.com/en-us/dotnet/core/tools/dotnet-restore
		if strings.EqualFold(cmd[i], "/p:RestoreLockedMode=true") {
			unpinnedDependency = false
			break
		}
	}
	return unpinnedDependency
}

// packageManagerCommand describes how to recognize one package manager's
// install commands and decide whether they are pinned.
type packageManagerCommand struct {
	isDownload func([]string) bool
	isUnpinned func([]string) bool
	// remediation is attached to unpinned commands when non-empty.
	remediation string
	depType     checker.DependencyUseType
}

// packageManagerCommands is checked in order, and only the first match is
// recorded.
var packageManagerCommands = []packageManagerCommand{
	{
		isDownload: isGoDownload,
		isUnpinned: isGoUnpinnedDownload,
		depType:    checker.DependencyUseTypeGoCommand,
	},
	{
		isDownload: isPipDownload,
		isUnpinned: isPipUnpinnedDownload,
		depType:    checker.DependencyUseTypePipCommand,
	},
	{
		isDownload: isNpmDownload,
		isUnpinned: isNpmUnpinnedDownload,
		depType:    checker.DependencyUseTypeNpmCommand,
	},
	{
		isDownload: isChocoDownload,
		isUnpinned: isChocoUnpinnedDownload,
		depType:    checker.DependencyUseTypeChocoCommand,
	},
	{
		// Nuget install and restore.
		isDownload: isNuget,
		isUnpinned: isNugetUnpinned,
		remediation: "pin your dependencies by either enabling central package management " +
			"(https://learn.microsoft.com/nuget/consume-packages/Central-Package-Management) " +
			"or using a lockfile (https://learn.microsoft.com/nuget/consume-packages/" +
			"package-references-in-project-files#locking-dependencies)",
		depType: checker.DependencyUseTypeNugetCommand,
	},
	// TODO(laurent): add other package managers.
}

func collectUnpinnedPackageManagerDownload(startLine, endLine uint, node syntax.Node,
	cmd, pathfn string, r *checker.PinningDependenciesData,
) {
	ce, ok := node.(*syntax.CallExpr)
	if !ok {
		return
	}

	c, ok := extractCommand(ce)
	if !ok {
		return
	}

	startLine, endLine = getLine(startLine, endLine, node)

	if len(c) == 0 {
		return
	}

	for _, pm := range packageManagerCommands {
		if !pm.isDownload(c) {
			continue
		}

		pinned := !pm.isUnpinned(c)
		// A new Remediation per dependency: NuGet post-processing appends
		// to its Text in place.
		var remediation *finding.Remediation
		if !pinned && pm.remediation != "" {
			remediation = &finding.Remediation{Text: pm.remediation}
		}
		r.Dependencies = append(r.Dependencies,
			checker.Dependency{
				Location: &checker.File{
					Path:      pathfn,
					Type:      finding.FileTypeSource,
					Offset:    startLine,
					EndOffset: endLine,
					Snippet:   cmd,
				},
				Pinned:      &pinned,
				Type:        pm.depType,
				Remediation: remediation,
			})
		return
	}
}

func recordFetchFileFromNode(node syntax.Node) (pathfn string, ok bool, err error) {
	ss, ok := node.(*syntax.Stmt)
	if !ok {
		return "", false, nil
	}

	cmd, ok := extractCommand(ss.Cmd)
	if !ok {
		return "", false, nil
	}

	if !isDownloadUtility(cmd) {
		return "", false, nil
	}

	// don't record pinned downloads as callers treat these files as unpinned
	if !hasUnpinnedURLs(cmd) {
		return "", false, nil
	}

	fn, ok := getRedirectFile(ss.Redirs)
	if !ok {
		return getOutputFile(cmd)
	}

	return fn, true, nil
}

func collectFetchProcSubsExecute(startLine, endLine uint, node syntax.Node, cmd, pathfn string,
	r *checker.PinningDependenciesData,
) {
	ce, ok := node.(*syntax.CallExpr)
	if !ok {
		return
	}

	c, ok := extractCommand(ce)
	if !ok {
		return
	}

	if !isInterpreter(c) {
		return
	}

	// Now parse the process substitution part.
	// Example: `bash <(wget -qO- http://website.com/my-script.sh)`.
	l := 2
	if len(ce.Args) < l {
		return
	}

	parts := ce.Args[1].Parts
	if len(parts) != 1 {
		return
	}

	part := parts[0]
	p, ok := part.(*syntax.ProcSubst)
	if !ok {
		return
	}

	if !strings.EqualFold(p.Op.String(), "<(") {
		return
	}

	if len(p.Stmts) == 0 {
		return
	}

	c, ok = extractCommand(p.Stmts[0].Cmd)
	if !ok {
		return
	}

	if !isDownloadUtility(c) {
		return
	}

	startLine, endLine = getLine(startLine, endLine, node)

	r.Dependencies = append(r.Dependencies,
		checker.Dependency{
			Location: &checker.File{
				Path:      pathfn,
				Type:      finding.FileTypeSource,
				Offset:    startLine,
				EndOffset: endLine,
				Snippet:   cmd,
			},
			Pinned: asBoolPointer(false),
			Type:   checker.DependencyUseTypeDownloadThenRun,
		},
	)
}

func isCommand(cmd []string, b string) bool {
	isBin := false
	for _, c := range cmd {
		if isBinaryName(b, c) {
			isBin = true
		} else if isBin && strings.HasPrefix(c, "-") && strings.Contains(c, "c") {
			return true
		}
	}
	return false
}

func extractInterpreterCommandFromArgs(args []*syntax.Word) (string, bool) {
	for _, arg := range args {
		if len(arg.Parts) != 1 {
			continue
		}
		part := arg.Parts[0]
		switch v := part.(type) {
		case *syntax.DblQuoted:
			if len(v.Parts) != 1 {
				continue
			}

			lit, ok := v.Parts[0].(*syntax.Lit)
			if !ok {
				continue
			}
			return lit.Value, true

		case *syntax.SglQuoted:
			return v.Value, true
		}
	}

	return "", false
}

func extractInterpreterAndCommandFromNode(node syntax.Node) (interpreter, command string, yes bool) {
	ce, ok := node.(*syntax.CallExpr)
	if !ok {
		return "", "", false
	}

	c, ok := extractCommand(ce)
	if !ok {
		return "", "", false
	}

	i, ok := extractInterpreterAndCommand(c)
	if !ok {
		return "", "", false
	}

	cs, ok := extractInterpreterCommandFromArgs(ce.Args)
	if !ok {
		return "", "", false
	}

	return i, cs, true
}

func nodeToString(p *syntax.Printer, node syntax.Node) (string, error) {
	// https://github.com/mvdan/sh/blob/24dd9930bc1cfc7be025f8b75b2e9e9f04524012/syntax/printer.go#L135.
	var buf bytes.Buffer
	err := p.Print(&buf, node)
	// This is ugly, but the parser does not have a defined error type :/.
	if err != nil && !strings.Contains(err.Error(), "unsupported node type") {
		return "", sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("syntax.Printer.Print: %v", err))
	}
	return buf.String(), nil
}

func validateShellFileAndRecord(pathfn string, startLine, endLine uint, content []byte, files map[string]bool,
	r *checker.PinningDependenciesData,
) error {
	in := bytes.NewReader(content)
	f, err := syntax.NewParser().Parse(in, pathfn)
	if err != nil {
		// If we cannot parse the file, register that we are skipping it
		var parseError syntax.ParseError
		if errors.As(err, &parseError) {
			content := string(content)
			r.ProcessingErrors = append(r.ProcessingErrors, checker.ElementError{
				Err: sce.WithMessage(sce.ErrShellParsing, parseError.Text),
				Location: finding.Location{
					Path:      pathfn,
					LineStart: &startLine,
					LineEnd:   &endLine,
					Snippet:   &content,
					Type:      finding.FileTypeSource,
				},
			})
			return nil
		}
		return sce.WithMessage(sce.ErrShellParsing, err.Error())
	}

	printer := syntax.NewPrinter()

	syntax.Walk(f, func(node syntax.Node) bool {
		cmdStr, e := nodeToString(printer, node)
		if e != nil {
			err = e
			return false
		}

		// interpreter -c "CMD".
		i, c, ok := extractInterpreterAndCommandFromNode(node)
		// TODO: support other interpreters.
		// Example: https://github.com/apache/airflow/blob/main/scripts/ci/kubernetes/ci_run_kubernetes_tests.sh#L75
		// HOST_PYTHON_VERSION=$(python3 -c 'import sys; print(f"{sys.version_info[0]}.{sys.version_info[1]}")')``
		if ok && isShellInterpreterOrCommand([]string{i}) {
			start, end := getLine(startLine, endLine, node)
			e := validateShellFileAndRecord(pathfn, start, end,
				[]byte(c), files, r)
			if e != nil {
				err = e
				return true
			}
		}

		// `curl | bash` (supports `sudo`).
		collectFetchPipeExecute(startLine, endLine, node, cmdStr, pathfn, r)

		// Check if we're calling a file we previously downloaded.
		// Includes `curl > /tmp/file [&&|;] [bash] /tmp/file`
		collectExecuteFiles(startLine, endLine, node, cmdStr, pathfn, files, r)

		// `bash <(wget -qO- http://website.com/my-script.sh)`. (supports `sudo`).
		collectFetchProcSubsExecute(startLine, endLine, node, cmdStr, pathfn, r)

		// Package manager's unpinned installs.
		collectUnpinnedPackageManagerDownload(startLine, endLine, node, cmdStr, pathfn, r)

		// TODO(laurent): add check for cat file | bash.
		// TODO(laurent): detect downloads of zip/tar files containing scripts.
		// TODO(laurent): detect command being an env variable.
		// TODO(laurent): detect unpinned git clone.

		// Record the file that is downloaded, if any.
		fn, b, e := recordFetchFileFromNode(node)
		if e != nil {
			err = e
			return false
		} else if b {
			files[fn] = true
		}

		// Continue walking the node graph.
		return true
	})

	return err
}

// The functions below are the only ones that should be called by other files.
// There needs to be a call to extractInterpreterCommandFromString() prior
// to calling other functions.
func isSupportedShell(shellName string) bool {
	for _, name := range supportedShells {
		if isBinaryName(name, shellName) {
			return true
		}
	}
	return false
}

func isShellScriptFile(pathfn string, content []byte) bool {
	return isMatchingShellScriptFile(pathfn, content, shellInterpreters)
}

// isSupportedShellScriptFile returns true if this file is one of the shell scripts we can parse. If a shebang
// is present in the file, the decision is based entirely on that, otherwise the file extension is used to decide.

func isSupportedShellScriptFile(pathfn string, content []byte) bool {
	return isMatchingShellScriptFile(pathfn, content, supportedShells)
}

func isMatchingShellScriptFile(pathfn string, content []byte, shellsToMatch []string) bool {
	// Determine if it matches the file extension first.
	hasShellFileExtension := false
	for _, name := range shellsToMatch {
		// Look at the prefix.
		if strings.HasSuffix(pathfn, "."+name) {
			hasShellFileExtension = true
			break
		}
	}

	// Look at file content.
	r := bytes.NewReader(content)
	scanner := bufio.NewScanner(r)
	// TODO: support perl scripts with embedded shell scripts:
	// https://github.com/openssl/openssl/blob/master/test/recipes/15-test_dsaparam.t.

	// Only look at first line.
	if !scanner.Scan() {
		return hasShellFileExtension
	}
	line := scanner.Text()

	//  #!/bin/XXX, #!XXX, #!/usr/bin/env XXX, #!env XXX
	if !strings.HasPrefix(line, "#!") {
		// If there's no shebang, go off the file extension.
		return hasShellFileExtension
	}

	line = line[2:]
	for _, name := range shellsToMatch {
		parts := strings.Split(line, " ")
		// #!/bin/bash, #!bash -e
		if len(parts) >= 1 && isBinaryName(name, parts[0]) {
			return true
		}

		// #!/bin/env bash
		if len(parts) >= 2 &&
			isBinaryName("env", parts[0]) &&
			isBinaryName(name, parts[1]) {
			return true
		}
	}

	return false // It has a shebang, but it's not one of our matching shells.
}

func validateShellFile(pathfn string, startLine, endLine uint,
	content []byte, taintedFiles map[string]bool, r *checker.PinningDependenciesData,
) error {
	return validateShellFileAndRecord(pathfn, startLine, endLine, content, taintedFiles, r)
}
