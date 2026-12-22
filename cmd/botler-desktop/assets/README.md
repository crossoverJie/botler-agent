# botler-agent app icon assets

## Included
- `botler-agent-icon-1024.png`: high-resolution master PNG.
- `botler-agent-icon-{16,32,64,128,256,512}.png`: common PNG sizes.
- `botler-agent.ico`: Windows icon.
- `botler-agent-icon.svg`: SVG wrapper embedding the 1024px PNG artwork.
  Note: this is not a path-based/vector-redrawn logo; the artwork remains raster.
- `botler-agent.iconset/`: macOS iconset source images.
- `build-macos-icns.sh`: run on macOS to generate `botler-agent.icns`.

## Suggested usage
- Electron / Tauri / Linux: use the 512px or 1024px PNG.
- Windows: use `botler-agent.ico`.
- macOS: run `./build-macos-icns.sh` on macOS and use the generated `.icns`.

## Notes
The artwork is a square app icon with a dark background, designed to remain legible
at small sizes. The SVG file is a convenient scalable container, but not a true
editable vector illustration. For a fully editable SVG, the cat artwork would need
to be redrawn as vector paths.
