# Icons

Vendored icon files, embedded with `//go:embed` and parsed once at
startup (`icon_assets.go`). They are taken as Iconify serves them,
`https://api.iconify.design/<set>/<name>.svg`, instead of being drawn
inline in `icons.go`, so the brand marks are the programs' own logos and
the avatar presets keep the stroke of their set.

- `si-*.svg`: [Simple Icons](https://simpleicons.org) (CC0), programs' and
  services' logos; the brands are their owners' trademarks. Used for the
  Telegram and WeChat channel marks in the chat timeline (and `si-openai.svg`
  for Codex, `si-claude.svg` for Claude Code, `si-opencode.svg` for OpenCode,
  `si-githubcopilot.svg` for GitHub Copilot and `si-codebuddy.svg` for
  CodeBuddy in the local agent list).
  - `si-telegram.svg`: `https://api.iconify.design/simple-icons/telegram.svg`
  - `si-wechat.svg`: `https://api.iconify.design/simple-icons/wechat.svg`
  - `si-claude.svg`: `https://api.iconify.design/simple-icons/claude.svg`
  - `si-openai.svg`: `https://api.iconify.design/simple-icons/openai.svg`
  - `si-opencode.svg`: `https://api.iconify.design/simple-icons/opencode.svg`
  - `si-githubcopilot.svg`: `https://api.iconify.design/simple-icons/githubcopilot.svg`
  - `si-codebuddy.svg`: `https://api.iconify.design/simple-icons/codebuddy.svg`
- `pi.svg`: [Pi](https://pi.dev) (MIT, © Earendil), the Pi agent logo,
  scaled to `24×24` from its mark on `pi.dev`.
- `lucide-*.svg`: [Lucide](https://lucide.dev) (ISC, © Lucide Contributors),
  the selectable avatar presets of the Identity settings, drawn in the
  theme's text color on the avatar disc.
  - `https://api.iconify.design/lucide/<name>.svg` for each `lucide-*.svg`.
