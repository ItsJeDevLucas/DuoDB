#!/bin/sh
# Copy the desktop client's UI into the server's admin panel.
# Usage: scripts/sync-webui.sh ../duodb-client
set -e
client="${1:-../duodb-client}"
cp "$client"/cmd/duodb-gui/ui/* webui/ui/
echo "webui/ui updated from $client"
