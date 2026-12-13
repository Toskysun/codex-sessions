# Third-party notices

This project derives its Codex session conversion approach and portions of its implementation from magpie (https://github.com/yetone/magpie), in particular internal/sessions/codex_provider.go and the session management UI workflow. internal/web/assets/magpie.css is a copy of upstream internal/gui/assets/app.css. The standalone HTML, JavaScript and layout overrides use that original stylesheet and the same Wails desktop host technology.

Upstream copyright: Copyright (c) 2026 yetone. Licensed under the MIT License; the full upstream license is preserved in LICENSE.

Per-account ChatGPT quota handling, OAuth refresh conventions and Windows manual proxy parsing are adapted from upstream internal/provider/subscription_usage.go, internal/provider/account.go, internal/provider/codex_request.go and internal/netproxy. This standalone implementation retains its own encrypted account vault and local HTTP API.

Go dependencies and their versions are listed in go.mod and go.sum. Their license notices are bundled in dist/DEPENDENCY_LICENSES.txt for the Windows distribution. Playwright is a development-only dependency and is not embedded in the executable.
