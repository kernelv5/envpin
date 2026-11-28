#!/usr/bin/env bash
# T24 QA 1c wrapper: no Wayland (so the fake xclip in lin-all.sh is the only clipboard candidate), then run lin-all.sh.
unset WAYLAND_DISPLAY
exec bash "$(dirname "$0")/lin-all.sh" "$1"
