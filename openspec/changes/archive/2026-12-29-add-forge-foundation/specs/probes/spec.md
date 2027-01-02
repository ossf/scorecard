# probes: Spec Delta

## REMOVED Requirements

### Requirement: Ecosystem Metadata

**Reason**: `ecosystem.clients` duplicated the per-forge check status
and was read only to validate its own values. It was also out of date:
no probe listed Azure DevOps, which runs checks that use them.
**Migration**: See `Ecosystem Languages`. Which forges a probe runs on
follows from its check's status in the forge declarations. A `def.yml`
that still has `clients` loads; the field is ignored.

## MODIFIED Requirements

### Requirement: Probe Definition File

Each probe SHALL have a `def.yml` with these fields: `id`, `lifecycle`,
`short`, `motivation`, `implementation`, `outcome` (a list of sentences
describing possible outcomes), `remediation` (defined in `remediation`), and
optionally `ecosystem` (with `languages`). Loading a definition SHALL fail
when `id` does not match the probe's name, `lifecycle` is not
`experimental`, `stable`, or `deprecated`, an ecosystem language is not
supported, or the remediation section is invalid. Because every finding is
built from the definition, an invalid definition SHALL make the probe fail
when it runs.

#### Scenario: Mismatched identifier

- **GIVEN** a `def.yml` whose `id` differs from the probe's name
- **WHEN** the probe tries to create a finding
- **THEN** the probe returns an invalid-definition error

#### Scenario: Invalid lifecycle

- **GIVEN** a `def.yml` with `lifecycle: beta`
- **WHEN** the definition is loaded
- **THEN** loading fails as invalid

## ADDED Requirements

### Requirement: Ecosystem Languages

A probe's `ecosystem.languages` SHALL use only supported language names:
`go`, `python`, `javascript`, `c++`, `c`, `typescript`, `java`, `c#`,
`ruby`, `php`, `starlark`, `scala`, `kotlin`, `swift`, `rust`, `haskell`,
`dockerfile`, `objectivec`, `f#`, or `all`. The ecosystem block SHALL be
optional; nine probes currently omit it.

#### Scenario: Unsupported language name

- **GIVEN** a `def.yml` listing language `cobol`
- **WHEN** the definition is loaded
- **THEN** loading fails as invalid
