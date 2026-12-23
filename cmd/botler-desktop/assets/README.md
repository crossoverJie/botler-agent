# botler-agent rounded app icon assets

## Files
- `botler-agent-icon-1024.png`: 1024px master PNG with transparent rounded corners.
- `botler-agent-icon-{16,24,32,48,64,128,256,512}.png`: resized PNG variants.
- `botler-agent.ico`: Windows multi-resolution icon.
- `botler-agent-icon.svg`: SVG wrapper embedding the master PNG.
- `botler-agent.iconset/`: macOS iconset source images.
- `build-macos-icns.sh`: run on macOS to generate `botler-agent.icns`.

## Usage
- Windows: use `botler-agent.ico`.
- macOS: run `./build-macos-icns.sh` on macOS, then use `botler-agent.icns`.
- Electron / Tauri / Linux: use the PNG variants as appropriate.

## Vector note
The SVG is a container embedding the PNG artwork, not a path-based editable vector. The rounded corners are transparent in the PNG assets.
