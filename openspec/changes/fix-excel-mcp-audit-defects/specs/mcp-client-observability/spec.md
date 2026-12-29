## Purpose

Defines truthful MCP client diagnostics by separating a currently maintained connection lease from the timestamp of the last authenticated application request.

## ADDED Requirements

### Requirement: Client status distinguishes connection presence from activity
The relay diagnostic status SHALL represent the current MCP connection lease separately from the last confirmed authenticated application request, and SHALL NOT treat initial registration time as both facts.

#### Scenario: Connected client is idle
- **WHEN** an MCP process remains connected and renews its connection lease without making an application request
- **THEN** diagnostics SHALL show the connection as current while preserving the earlier last-request time

#### Scenario: Client makes an authenticated request
- **WHEN** a registered MCP client successfully reaches an authenticated relay endpoint
- **THEN** the relay SHALL refresh that client's last confirmed request time and current connection evidence

#### Scenario: Client process stops
- **WHEN** the connection lease is no longer renewed within its bounded validity period
- **THEN** diagnostics SHALL stop reporting a current connection without falsifying the stored time of its last confirmed request

### Requirement: Live clients recover diagnostic presence after relay restart
A running MCP client SHALL restore its connection lease after relay state is lost without requiring the user to restart that client.

#### Scenario: Relay restarts while MCP client remains open
- **WHEN** the relay restarts and loses in-memory client observations
- **THEN** the client's next lease renewal or authenticated application request SHALL re-establish current diagnostic presence

#### Scenario: First request after relay restart
- **WHEN** a cached MCP relay client sends a valid request after the relay has forgotten its registration
- **THEN** the relay and client SHALL refresh or recreate diagnostic identity without rejecting otherwise authorized workbook work solely because the old observation is absent

### Requirement: Diagnostic evidence remains bounded and validated
Connection leases and activity evidence SHALL remain authenticated, size-bounded, time-bounded, and attributable only to supported client labels.

#### Scenario: Unauthenticated activity claim
- **WHEN** a request attempts to create or refresh client diagnostic evidence without valid owner authorization
- **THEN** the relay SHALL reject or ignore that evidence

#### Scenario: Invalid client identity or label
- **WHEN** activity metadata contains an invalid identity, duplicate header, unsupported label, or future timestamp
- **THEN** the relay SHALL NOT promote it into trusted diagnostic evidence

#### Scenario: Registry reaches its limit
- **WHEN** more client identities are observed than the bounded registry permits
- **THEN** the relay SHALL retain a deterministic bounded set and continue returning schema-valid status

