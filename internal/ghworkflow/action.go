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

package ghworkflow

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

var errNotScalar = errors.New("not a scalar")

// Action is a parsed action metadata file (action.yml or action.yaml).
type Action struct {
	// Image is the `runs.image:` value of a Docker action, nil if absent.
	Image *String
	// Uses holds the `uses:` value of each composite action step that has one.
	Uses []*String
}

// ParseAction parses the content of an action metadata file. The external
// workflow parser doesn't report positions in these files, so they are read
// as plain YAML.
func ParseAction(content []byte) (*Action, error) {
	var metadata struct {
		Runs struct {
			Image *yamlString `yaml:"image"`
			Steps []struct {
				Uses *yamlString `yaml:"uses"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(content, &metadata); err != nil {
		return nil, fmt.Errorf("parse action metadata: %w", err)
	}

	action := &Action{Image: (*String)(metadata.Runs.Image)}
	for _, step := range metadata.Runs.Steps {
		if step.Uses != nil {
			action.Uses = append(action.Uses, (*String)(step.Uses))
		}
	}
	return action, nil
}

// yamlString decodes a YAML scalar into a String, keeping its position.
type yamlString String

func (s *yamlString) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: %w", node.Line, errNotScalar)
	}
	s.Value = node.Value
	s.Pos = &Pos{Line: node.Line, Col: node.Column}
	return nil
}
