#!/bin/bash
# A daily update window (the owner, 2026-12-22: "for live server we will schedule updates daily at 3am CST"):
# a staged build goes in at 03:00 Central and at no other time, with players kept in (swap_keep.sh, beside this
# script: a 60 s warning, then a few seconds' stand). Debian's cron has no time zones, so cron runs this on every
# hour and it goes on only when it is 3 o'clock in Chicago (09:00 UTC, 08:00 in summer). Staging is
# swap_when_empty.sh's, which must not run for the same server: it would swap whenever the server is empty.
#
#   0 * * * * EQOA_UNIT=eqoa-game /path/to/swap_daily.sh >> $HOME/eqoa-swap/swap.log 2>&1
#
# EQOA_WINDOW_HOUR (03) and EQOA_WINDOW_TZ (America/Chicago) move the window. A fix that cannot wait is still
# swapped by hand with swap_keep.sh.
set -uo pipefail
SWAP=${EQOA_SWAP_DIR:-$HOME/eqoa-swap}
[ "$(TZ=${EQOA_WINDOW_TZ:-America/Chicago} date +%H)" = "${EQOA_WINDOW_HOUR:-03}" ] || exit 0
log() { echo "$(date -u '+%Y-%m-%d %H:%M:%S') $*"; }

if [ ! -f "$SWAP/pending/gameserver" ]; then
	log "daily window: nothing staged"
	exit 0
fi
log "daily window: swapping in the staged build"
# swap_keep.sh writes swap.log itself (cron sends ours there too)
"$(dirname "$0")/swap_keep.sh" > /dev/null
code=$?
[ "$code" = 0 ] || log "daily window: swap_keep.sh ended $code (2 is a cold staging, to be swapped by hand)"
exit "$code"
