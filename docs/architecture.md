# Architecture

## Bash permission decision (after H2b wave 1)

```mermaid
flowchart TD
    A["Parse into subcommands: pipes, &&, subshells, $(...)"]
    A -->|does not parse| X["One subcommand, never read-only"]
    A --> B["Unescape each word like bash; $'...' and $#quot;...#quot; are dynamic"]
    B --> C["Command words vs rules: deny, plan, protected, bypass, ask, allow, outside cwd, read-only list"]
    B --> D["Input redirect targets: decided as reads"]
    B --> E["Output redirect targets: decided as writes"]
    D --> F["Glob targets: checked on every match"]
    E --> F
    C --> G["Strongest answer wins: deny > ask > allow"]
    F --> G
    G --> H["-p mode: ask becomes a denial the model sees"]
```

Bash is parsed into subcommands, including those inside pipes, &&, subshells and $(...); an unparseable command counts as one subcommand that is never read-only. Each word is unescaped like bash, and $'...' and $"..." are dynamic. For each subcommand, three checks run: command words against the rules in order (deny, plan mode, protected paths, bypass, ask rules, allow rules, read-only list), input redirect targets as reads, output redirect targets as writes. Redirect targets with glob characters are checked on every matching file, and the strongest answer of all checks wins: deny over ask over allow. In -p mode an ask becomes a denial that the model sees as the tool result.

## Configuration layers

```mermaid
flowchart TD
    A["Embedded defaults"] --> B["User file ~/.config/torno/config.toml: trusted, full schema"]
    B --> C["Project file .torno/config.toml: untrusted, deny/ask, mode default or plan, default_model, new aliases"]
    C --> D["Command-line flags"]
    C -.->|anything else| E["Load error"]
```

Configuration is layered: embedded defaults, then the user file, then the project file, then command-line flags. Scalars from later layers override earlier ones; rule lists add up, so a deny in any layer wins. The user file ~/.config/torno/config.toml is trusted with the full schema; .torno/config.toml is untrusted and may only add deny and ask rules, set mode to default or plan, set default_model, and add new model aliases on known providers; anything else is a load error.

## Path rules and symlinks (after H2b wave 2)

```mermaid
flowchart TD
    A["Path from a read, edit or write call"] --> B["Resolve symlinks: real path"]
    B --> C["Deny and ask rules: match the given OR the real path"]
    B --> D["Allow rules: match the real path only"]
    C --> E["Strongest answer wins"]
    D --> E
```

A symlink inside an allowed folder cannot carry that permission to a file outside it, because allow rules only look at where the link really points. Deny and ask rules look at both names, so a deny on the real file holds even through a link and even in bypass mode. Relative rules are matched against the project root and against its resolved form, so they keep working when the root itself lives under a symlink. For bash, deny and ask rules also match the end of a command, so wrappers such as `timeout 5` or `exec` cannot hide a denied `git push`.

## Bash sandbox (after H2b wave 4)

```mermaid
flowchart TD
    A["torno starts"] --> B{"sandbox setting in user config"}
    B -->|off| C["bash runs unsandboxed, one warning"]
    B -->|on, default| D{"bwrap usable?"}
    D -->|no| E["refuse to start, explain risk and the two ways out"]
    D -->|yes| F["each bash call runs inside bwrap"]
    F --> G["write: working directory and /tmp only"]
    F --> H["protected paths read-only"]
    F --> I["network off unless sandbox_network = true"]
```

Permission rules decide whether a command may run; the sandbox limits what it can do once it runs, so a command that slips past the rules still cannot write outside the project or reach the network. The sandbox is on by default and only the user config can turn it off; the project config cannot touch it. If bubblewrap cannot run, torno stops instead of silently running without protection.
