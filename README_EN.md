# VibeOne

[简体中文](README.md) · English · [Releases](https://github.com/jiji262/vibeone/releases) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

VibeOne is a local desktop relay for Grok Build, Claude Code and Codex. Connect multiple models to each provider, choose a different route per tool and see estimated costs from activity on this computer. Model requests go from your computer to the endpoints you select.

**Free and open source from 0.2.0.** All desktop features work without a VibeOne account, activation or device registration. Your providers and third-party services may still charge for use. VibeOne has no ads or product analytics. Application updates are checked only on request.

![Relay dashboard with sample data](docs/screenshots/relay.png)

## Getting started

1. Download version 0.2.0 or later from [Releases](https://github.com/jiji262/vibeone/releases), verify the archive against SHA256SUMS and unpack it. You can also [build from source](#building-from-source).
2. **Opening the app starts the local relay automatically and reapplies saved integrations.** Read [what changes on your machine](#what-changes-on-your-machine) before launching. Use the controls on the relay page to stop or restart the service.
3. In Models, add a provider URL and your API key. Select models and run a connection test. On the page for your tool, review the changes before enabling its integration.
4. For a local usage dashboard, open Usage. Claude Code and Codex history, live usage, estimated cost, CSV export and annual review are available independently of the Grok Build root certificate. Hide costs before sharing an annual report if needed.

| Platform | Archive ending | Notes |
| --- | --- | --- |
| macOS | `macos-arm64.tar.gz`, `macos-amd64.tar.gz` | Apple Silicon or Intel. Ad-hoc signed, without Apple notarization. Check the source and checksum before use. |
| Windows x64 | `windows-amd64.zip` | Beta. Certificate trust affects all users of the machine. |
| Linux x64 | `linux-amd64.tar.gz` | Experimental. Requires GTK 3 and WebKitGTK 4.1. Some desktop integrations are platform-specific. |

**Upgrading from an earlier build** — Disable any integrations you no longer want before stopping the relay and quitting the old version. Back up the data directory and client settings securely. If you cannot access the old interface, quit the process and make backups before installing the new archive directly. Keep the existing data directory. Stopping the service leaves integration switches on, so they take effect again on launch. Startup and relay operation ignore legacy activation files. Generating a diagnostic preview may read the old file locally to redact historical log entries. It never deletes the file.

## Year in Review

Open Usage and choose Year in Review to turn a year of tokens and estimated cost into one picture. Each ring or barb is one day, colored by the model you used most that month. Save it as an image, a long report or a PDF, or use cloudflared to create a temporary link that lasts up to 24 hours. You can hide costs before sharing.

> **All data used in Year in Review stays on this computer and is never uploaded to a server.** The images contain no project names, file paths, conversations or provider names. The one exception: if you create a temporary link, the report’s long image goes through Cloudflare to anyone who opens it.

![Year in Review with sample data](docs/screenshots/annual-review-en.png)

## What changes on your machine

- On macOS and Windows, if the local certificate is trusted, starting the relay can update Grok Build proxy settings and the sign-in cache. Without trust, VibeOne tries to clear its own previous changes. On macOS it also checks for and tries to remove obsolete shared certificates. Signing in for plugins, Skills and MCP is optional.
- On Linux, the app does not manage system certificate trust. Startup still attempts to update Grok Build settings. Back them up before opening the app.
- An unreadable Grok Build configuration, conflicting proxy settings or an existing macOS `NODE_EXTRA_CA_CERTS` pointing elsewhere will prevent the changes and may prevent startup. Back up your settings and review the conflict without removing corporate network requirements.
- Claude Code integration changes selected environment entries in `~/.claude/settings.json`. On restore, changes to unrelated entries are normally preserved.
- Codex integration (beta) changes `~/.codex/config.toml` and `auth.json`. Settings are restored at field level where possible. Restoring the authentication file replaces the entire file. A sign-in or key change made during integration can be lost.
- For cleanup, remove the local certificate from the Grok Build page first, then use the cleanup action in Settings under the list of changes made by VibeOne. Check that restoration succeeded before deleting local state.

## Network and privacy

| Destination | When and what |
| --- | --- |
| Your configured provider | Model traffic, model discovery and connectivity checks send the necessary credentials and request data. |
| Search providers and target sites | Grok Build agent web search sends search terms to Baidu, with DuckDuckGo as fallback. Page retrieval contacts the requested URL. |
| Grok Build services | Requests outside the configured model route can go to Grok Build. Optional account integration uses account credentials for relevant requests. |
| ChatGPT | The optional local Codex account provider uses OAuth and sends requests to ChatGPT. |
| GitHub | Manual app and curated price checks contact GitHub. Project and feedback links open in your default browser using its network and sign-in settings. Community price updates fetch the LiteLLM price file from raw.githubusercontent.com. Automatic community price refresh is on by default, can be disabled and retries failures at most hourly. |
| Cloudflare | Only after you create a temporary link in the annual review, until you stop sharing, quit the app or 24 hours pass. It publishes the report image to anyone who has the link, through the cloudflared you installed. cloudflared does not follow the outbound proxy setting. |
| Local system and existing OpenTelemetry destinations | Optional live usage (off by default) receives data on 127.0.0.1:18082 and can forward it to your previously configured exporters. Data may include paths, commands, tool output and any prompt logging enabled elsewhere. |

Settings also controls outbound proxy use. Localhost traffic stays local. Inspect and redact reports before sharing them. Configurations, recovery copies and WebView caches may contain plaintext keys.

## Removing the app

Stop integrations and finish the cleanup above. If you cannot start the application, follow the [certificate removal instructions](README.md#完全卸载) for your OS. Quit VibeOne. Only after backing up anything you need, remove the app and its data at `~/.vibeone` (Windows `%USERPROFILE%\.vibeone`). The folder includes `config.yaml` and `config.yaml.bak-*`. Remove the associated UI cache at `~/Library/WebKit/com.vibeone.app` on macOS or the matching executable folder under `%APPDATA%` on Windows.

## Building from source

Use Go 1.26.3, Node.js 24, Yarn Classic 1.22.22, Task 3 and protoc 35.1. Install Xcode Command Line Tools on macOS. Linux builds require GCC, pkg-config and the GTK 3 and WebKitGTK 4.1 development libraries. Put the Go bin directory on your PATH.

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0-alpha.74
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.20.0
task common:build:frontend
go build ./...
go test ./...
(cd frontend && npm test)
```

A build needs no Grok Build installation, service credentials or VibeOne account. Use `task dev` for development or `task build` to package the host application. See [CONTRIBUTING.md](CONTRIBUTING.md) for checks and release procedures.

## Attribution

VibeOne builds on the Go version of [leookun/cursor-byok](https://github.com/leookun/cursor-byok). The [MIT license](LICENSE) retains the original copyright and permission notice. See [third-party notices](THIRD_PARTY_NOTICES.md) and [dependency licenses](THIRD_PARTY_LICENSES.txt). This is an independent project. Trademarks and third-party services remain subject to their owners’ terms, including the [applicable service terms](https://cursor.com/terms-of-service).

## Links

- [LINUX DO](https://linux.do/), a Chinese-language tech community
