#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
iconutil -c icns botler-agent.iconset -o botler-agent.icns
echo "Created botler-agent.icns"
