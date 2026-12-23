# macOS app icon set

Derived from `../botler-agent-icon-1024.png` for macOS's own icon grid, so
Dock, Cmd-Tab and Finder draw Botler at the same size and silhouette as every
other Mac app:

- an 820-point artwork tile centered in a 1024-point transparent canvas
  (102-point margin on each side), masked to the macOS superellipse
  (exponent 5);
- `botler-agent-icon-{16,24,32,48,64,128,256,512,1024}.png`;
- `botler-agent.icns` packed from those renditions (used by `mygo.json`
  `macos.icon` for `make package-desktop`, and embedded at 512px for a plain
  `go build` binary's Dock icon).

Regenerate after changing the master icon:

```sh
go run ./scripts/desktopicons
```
