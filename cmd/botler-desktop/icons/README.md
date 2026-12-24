# Icons

Vendored icon files, embedded with `//go:embed` and parsed once at
startup (`icon_assets.go`). They are taken as Iconify serves them,
`https://api.iconify.design/<set>/<name>.svg`, instead of being drawn
inline in `icons.go`, so the brand marks are the programs' own logos and
the avatar presets keep the stroke of their set.

- `si-*.svg`: [Simple Icons](https://simpleicons.org) (CC0), programs' and
  services' logos; the brands are their owners' trademarks. Used for the
  Telegram and WeChat channel marks in the chat timeline.
  - `si-telegram.svg`: `https://api.iconify.design/simple-icons/telegram.svg`
  - `si-wechat.svg`: `https://api.iconify.design/simple-icons/wechat.svg`
- `lucide-*.svg`: [Lucide](https://lucide.dev) (ISC, © Lucide Contributors),
  the selectable avatar presets of the Identity settings, drawn in the
  theme's text color on the avatar disc.
  - `https://api.iconify.design/lucide/<name>.svg` for each `lucide-*.svg`.
