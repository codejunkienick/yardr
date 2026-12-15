# Connectors

A connector is a service yardr calls or hears. Its directory declares
`kind: source` in `pack.yaml`; see [lines.md](lines.md#packyaml) for the shared
directory, naming, URL and digest rules. A connector is imported into the yard,
never into a depot.

## A connector

```yaml
# packs/linear/pack.yaml
name: linear
kind: source
```

This example imports one named service into the yard. A connector has setup
notes and declared sources; it has no flows, groups or crew. It is imported
with no `--depot`:

```sh
yardr connector check linear
yardr connector apply linear
yardr connector show linear
yardr connector list
yardr connector install linear
```

Lines and connectors meet at a source name. A line says what stages and events
use the source; the connector declares how yardr calls or hears the service.
Apply the connector first, then apply the line whose flow uses it.

## pack.yaml


A connector has a name, `kind: source`, optional setup notes and declared
sources:

```yaml
# packs/linear/pack.yaml
name: linear
kind: source
setup: SETUP.md

sources:
  linear:
    declaration: linear.yaml
```

The allowed top-level keys are `name`, `kind`, `setup`, `sources`, `presets`
and the API metadata. A connector has no flows, groups or crew. It cannot
declare `limits`.

## A connector declaration

Each `sources.<name>.declaration` names a YAML file that `yardr source add`
could read. The declaration names the service's address, credential,
commands, hooks and calls:

```yaml
name: example
about: An example service
credential:
  url: true
calls:
  read:
    about: Read an item
    in: {}
    out: {}
```

The declaration may name `hook`, `thread`, `link` and `git` command programs.
Relative program paths are beside the declaration and are copied under
`<home>/sources/<name>/`. The declaration is kept as the connector declares it.

Connector setup notes stay as the connector author's words. They say where a
webhook is made, which events it needs and how to test the wiring.

## yardr connector check

```sh
yardr connector check <connector> [--diff] [--json]
```

The command prints the setup plan, declaration changes and command files. It
writes nothing. It refuses a missing declaration, unknown key, invalid call or
changed digest that a pin does not accept.

Use `--diff` to compare an existing declared source with the new declaration.
Use `--json` for the plan as data.

## yardr connector apply

```sh
yardr connector apply <connector> [--source-env <source>=<file>] [--notify <user>=<source>[,<file>]]
    [--source-base <source>=<name>] [--sha256 <digest>] [--prune] [--yes]
```

The command imports the connector into the yard. It adds or replaces its
declared source and command files. Existing service settings are kept unless
the connector's setup flags replace them.

The optional flags set state for one setup:

| flag | sets |
|---|---|
| `--source-env <source>=<file>` | the source credential file |
| `--notify <user>=<source>[,<file>]` | who receives notifications |
| `--source-base <source>=<name>` | the region or account base |
| `--sha256 <digest>` | the exact connector bytes |
| `--prune` | removes an earlier source entry no longer declared |

Applying twice is unchanged when the declarations and programs match.

A connector declares the credentials a service needs, but carries neither
their values nor an environment file. `--source-env` names a credential
file the operator keeps;
`--notify` chooses a user and their notification file; `--source-base`
chooses a declared region or account base. The apply plan reports missing
credential and notification setup. These values can also be set after import
with `yardr source set` and `yardr user set`.

## yardr connector show

```sh
yardr connector show <connector>
```

The command prints the connector's name, setup notes, declared sources,
presets and import record.

## yardr connector list

```sh
yardr connector list [--json]
```

The command lists connectors imported into the yard.

## yardr connector install

```sh
yardr connector install <connector>
```

The command is shorthand for applying an embedded connector and carrying out
its setup plan. It asks for missing credentials and setup choices instead of
writing them without a terminal.

## Presets

Presets suggest source grants:

```yaml
presets:
  read:
    about: Read mail and threads; write nothing
    grants:
      google-mail: [read]
  drafts:
    about: Read mail and write drafts
    grants:
      google-mail: [read, draft]
```

`check` refuses an undeclared source or unknown call. `show` prints presets in
file order. A preset grants nothing by itself. The operator approves grants
with:

```sh
yardr source grant <source> --preset <name>
```

## Needs

A line or another yard object can need a declared connector:

```yaml
needs:
  - connector: github
```

The need is met only while the yard declares the source. Otherwise doctor and
the need report print `yardr connector apply <name>`.

A connector's declaration can also name a program its commands run, under its
own `needs`:

```yaml
needs:
  - { program: jq }
```

Where the machine lacks the program, `yardr doctor`, the connector's setup card
and `yardr connector install <connector>` name it before a call fails. The
`install` of a need is optional. With one (`install: [install-jq]`, a file
beside the declaration), `yardr connector install` runs it. Without one, as
above, the yard installs nothing: it names the program, and the operator
installs it with the machine's package manager. A program that an install leaves
where the server's PATH does not reach names that place in `any`
(`any: [~/.local/bin/gws]`, as the Google connectors name where their install
puts gws), and the yard finds it there. `env`, which names another path to the
program, `any`, and how an install runs are in
[pack-api.md](pack-api.md#what-a-sources-command-gets).

## The shipped connectors

| connector | service |
|---|---|
| `linear` | Linear webhooks and issue status |
| `github` | GitHub webhooks, threads, pull requests and CI |
| `google-mail` | Gmail reads and draft writes |
| `google-drive` | Drive listing, reading and document creation |
| `google-drive-shared` | Shared Drives listed, their files listed, read and downloaded |
| `google-docs` | Document and slide reads and edits |
| `google-calendar` | Calendar listing and event edits |
| `google-sheets` | Spreadsheet tab and value reads, row appends and range writes |
| `google-chat` | A Google Chat app's mentions and direct messages, with their uploaded files, answered in their threads |
| `telegram` | Telegram notifications and operator chat |
| `pushover` | Pushover notifications |
| `slack` | Slack mentions and direct messages |
| `posthog` | PostHog reads and error issue hearing |
| `webhook` | an arbitrary webhook sender or receiver |
| `routine` | a person's routine service |
| `cloudflare` | Cloudflare accounts, DNS, tunnels, cache rules, Workers and Email Routing |

The Google connectors are separate so each one applies and checks on its own
card. A connector may also be a notification source, with `notify: true` in
its declaration.
