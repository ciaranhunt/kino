<!--
Sync Impact Report
- Version change: unratified template → 1.0.0
- Modified principles: template placeholders → I. Small, Cohesive System; II. Stable External Contracts; III. Secure by Default; IV. Verifiable Behavior; V. Operable and Recoverable
- Added sections: Architecture and Security Constraints; Engineering and Delivery Standards
- Removed sections: none
- Follow-up TODOs: none
-->

# Kino Constitution

## Core Principles

### I. Small, Cohesive System

Build the smallest cohesive system that meets an accepted user need. Prefer a single deployable process and clear package boundaries before adding services, queues, or infrastructure. Add a dependency or abstraction only when it solves a stated requirement and its operational cost is understood.

### II. Stable External Contracts

Every externally consumed HTTP or file-format contract MUST be documented and versioned. Resource identifiers MUST be stable and MUST NOT expose database row numbers or filesystem paths. Internal domain models MUST NOT depend on one client protocol. Protocol-specific compatibility belongs in an adapter with its own contract tests and explicit compatibility claims.

### III. Secure by Default

Authentication and authorization MUST be enforced on the server for every protected catalog, artwork, progress, and media request. Filesystem access MUST remain within administrator-configured roots. Secrets and password material MUST NOT be stored or logged in plain text. Browser sessions MUST use safe cookie settings and protect state-changing requests against cross-site request forgery. Security-sensitive behavior requires negative tests.

### IV. Verifiable Behavior

Requirements MUST map to observable acceptance behavior. Core domain rules, persistence boundaries, authorization, scanner decisions, and media HTTP semantics MUST have meaningful automated tests. Tests MUST verify behavior at the narrowest useful boundary and include integration coverage where storage, HTTP, or filesystem behavior affects correctness. Avoid tests that only repeat implementation structure.

### V. Operable and Recoverable

The service MUST report actionable startup, scan, and request failures without exposing secrets or private filesystem details to unauthorized users. Persistent state MUST have a documented location and backup/restore expectations. Schema changes MUST be versioned and applied through repeatable migrations. A failed scan or restart MUST NOT silently destroy the last usable catalog or user progress.

## Architecture and Security Constraints

- The initial product target is a single-node Go service with a built-in web client and local persistent storage. Any departure MUST cite a user requirement and document its operational cost.
- Media bytes remain in user-configured media directories. The application stores catalog and user state only; removing a library MUST NOT delete media files.
- HTTP handlers and presentation code MUST call application use cases rather than depend directly on persistence implementations.
- The application MUST reject path traversal and symlink escapes from configured media roots, and MUST re-check authorization before serving media or artwork.
- V1 does not claim Emby API compatibility. Future Emby compatibility MUST be implemented as a separately documented adapter and proven against named target clients before being advertised.
- New runtime dependencies MUST be justified in the relevant research or plan document, including platform support, maintenance, and operational impact.

## Engineering and Delivery Standards

- Feature work MUST have a specification with testable scenarios and a bounded out-of-scope section before implementation begins.
- Implementation plans MUST identify dependencies, data constraints, externally visible contracts, security boundaries, and a runnable validation path.
- User-visible behavior and data constraints MUST be tested. Tests for security boundaries, persistence, scanner matching, and byte-range behavior are required when those behaviors change.
- Changes MUST pass gofmt and the applicable Go test suite. New API or schema behavior MUST update its contract and migration documentation in the same change.
- Completion reports MUST state what changed and what validation ran; they MUST distinguish passed checks from deferred or environment-dependent checks.

## Governance

This Constitution governs feature specifications, plans, tasks, implementation, and review. A feature plan MUST identify relevant principles and record any exception with its user need, alternatives considered, and a follow-up or expiry condition. Security and contract principles cannot be waived silently.

Amendments require a documented reason and review of affected specifications, plans, contracts, and implementation guidance. Versioning follows semantic rules: MAJOR for incompatible governance changes, MINOR for new principles or materially expanded obligations, and PATCH for clarifications that do not change obligations. Every amendment updates the version and last-amended date. Reviewers MUST check changes against this Constitution before acceptance.

**Version**: 1.0.0 | **Ratified**: 2026-12-22 | **Last Amended**: 2026-12-22
