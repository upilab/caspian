{{- /* Template of the caspian/AGENTS.md that `caspian init` writes, with an example in each section (see
internal/config/orgs.go); this comment is not written. It fills in .Generated, the "Generated
with" line, and .Project. */ -}}
<!--
{{.Generated}}

Instructions for the AI agents in the VMs of this project.

Caspian adds them to /work/AGENTS.md at every start, after its own part
about the sandbox.

Each section below holds an example in a comment. Replace it with your
project's text. Agents read comments too, but know that they are only
examples.
-->

# The project {{.Project}}

<!--
Example:

project1 is organization1's online store. Customers browse the catalogue, order
and pay; the warehouse ships the orders.
-->

## Repositories

<!--
Example: clone these into /work.

- https://gitlab.com/organization1/project1-web: the web shop (TypeScript, React).
- https://gitlab.com/organization1/project1-api: the API behind it (Python, FastAPI).
- https://gitlab.com/organization1/project1-infra: the deployment (Terraform).
-->

## Setup and getting started

<!--
Example:

1. In /work/project1-api, run make setup.
2. make run starts the API on port 8000.
3. In /work/project1-web, npm install, then npm run dev.
-->

## Testing

<!--
Example:

- Unit tests: make test, in each repository.
- End-to-end tests: make e2e in project1-web, with the API running.
-->

## How to work

<!--
Example:

- Work on a branch named after the issue: 123-short-description.
- Never push to main: open a merge request.
- Commit messages: one line that says what changes, then why.
-->

## Ask first

<!--
Example: stop and ask the developer before you

- change the database schema;
- add a dependency;
- delete data or files you did not create.
-->

## Troubleshooting

<!--
Example:

- The test device (DUT) does not answer: check that the lab gateway
  10.20.0.5 is reachable, then reset the device with make dut-reset.
- make setup misses a system package: ask the developer to add it to the
  setup repository's Containerfile and rebuild the image.
-->
