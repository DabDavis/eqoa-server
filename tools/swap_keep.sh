#!/bin/bash
# Swaps the staged game server binary in WITHOUT ending anyone's session (internal/network/udp/keep.go;
# the user, 2026-11-06: "is there a way to keep folks in world and not boot with a restart"). The running
# server is signalled (SIGUSR2): it tells everyone in the world, saves them as a shutdown does, writes its
# sessions down beside the database and, finding keep.hold there, writes keep.saved and waits. This script
# then copies the database (after the save: a rollback keeps everyone's places), runs the staging's
# before.sh under `timeout` (the clients wait about 30 s for a silent server: a data step must be short),
# moves the new binary into place and removes keep.hold; the server re-execs into the new binary with the
# game's socket open, and the new process puts every session back and every creature as it was (a row before.sh
# changed wins: entity/keepnpc.go). Players see the server stand still for a few seconds and a dump where they stand.
#
# Everyone in the world is warned a minute before all of that (the user, 2026-11-07: "lets make the running
# reboot have a 1 minute warning before it happens"): SIGUSR1, and $EQOA_KEEP_WARN seconds (60; 0 no warning and
# no wait). No wait with nobody in the world, nor from a binary that does not answer it (one from before this).
#
# Staging is swap_when_empty.sh's: $SWAP/pending/{gameserver,sha256}, an optional before.sh and an optional
# after.sh, run once the new server is up (a data step that needs the new code; it makes its own backup). A staging
# with a file named `cold` in it is refused here (its data step is long, or it needs the server stopped): swap
# it the old way. A server that does not say it took the signal within 10 s (a binary from before this, on which
# SIGUSR2 does nothing) is left as it was, and nothing is swapped (exit 3): the first swap INTO a binary that
# keeps sessions is a cold one. One that did take it has $EQOA_KEEP_SAVE_MAX seconds (120) to save.
#
# If before.sh fails or runs past $BEFORE_MAX seconds: the database goes back to the copy made after the save,
# the old binary stays, keep.hold is removed, and the server re-execs into the same binary (the sessions
# kept). If the new binary has not put the sessions back $EQOA_KEEP_RESUME_MAX seconds (300) after the exec, or
# has died, or does not listen: it is stopped, the old binary goes
# back (and the database, when a before.sh ran) and is started: the sessions end, as a cold swap ends them.
#
#   EQOA_UNIT=eqoa-game ./swap_keep.sh        (on the box; logs to $SWAP/swap.log)
set -uo pipefail
DIR=${EQOA_DIR:-$HOME/eqoa-server}
UNIT=${EQOA_UNIT:-eqoa-gameserver}
AUTH_PORT=${EQOA_AUTH_PORT:-9735}
SWAP=${EQOA_SWAP_DIR:-$HOME/eqoa-swap}
GAME_LOG=${EQOA_GAME_LOG:-$DIR/gameserver.log}
BEFORE_MAX=${EQOA_BEFORE_MAX:-12}
SAVE_MAX=${EQOA_KEEP_SAVE_MAX:-120}
PENDING=$SWAP/pending
HOLD=$DIR/keep.hold
SAVED=$DIR/keep.saved

exec 9>"$SWAP/.lock"
flock -w 120 9 || { echo "the swap lock is held"; exit 1; }
log() { echo "$(date -u '+%Y-%m-%d %H:%M:%S') $*" | tee -a "$SWAP/swap.log"; }
[ -f "$PENDING/gameserver" ] || { echo "nothing staged"; exit 1; }
if [ -e "$PENDING/cold" ]; then
	log "keep: the staging says cold (pending/cold): swap it the old way"
	exit 2
fi
when=$(date -u '+%Y%m%d-%H%M%S')
got=$(sha256sum "$PENDING/gameserver" | cut -c1-64) || exit 1
want=$(tr -d ' \n' < "$PENDING/sha256" 2>/dev/null)
[ "$want" = "$got" ] || { log "keep: the staged binary is $got, its sha256 file says '${want:-nothing}': refused"; exit 1; }
pid=$(systemctl show -p MainPID --value "$UNIT" 2>/dev/null)
[ -n "$pid" ] && [ "$pid" -gt 0 ] || { log "keep: $UNIT has no running process"; exit 1; }
cp -p "$DIR/gameserver" "$DIR/gameserver.bak-$when-pre-swap" || exit 1

listening() {
	for _ in $(seq 1 120); do
		ss -Hltn "( sport = :$AUTH_PORT )" | grep -q . && return 0
		sleep 0.5
	done
	return 1
}
db_back() {
	# Restore through SQLite so other connections see a coherent WAL.
	if (cd "$DIR" && [ -s "eqoa.db.bak-$when-pre-swap" ] &&
		sqlite3 -bail -cmd ".timeout 5000" eqoa.db ".restore eqoa.db.bak-$when-pre-swap"); then
		log "keep: the database is back as the server saved it"
	else
		log "keep: THE DATABASE COULD NOT BE PUT BACK from $DIR/eqoa.db.bak-$when-pre-swap"
		return 1
	fi
}

# warn tells everyone in the world and waits, by what the server says it did.
warn() {
	local told start
	WARN=${EQOA_KEEP_WARN:-60}
	[ "$WARN" -gt 0 ] || return 0
	start=$(wc -l < "$GAME_LOG")
	kill -USR1 "$pid"
	told=""
	for _ in $(seq 1 30); do
		told=$(tail -n "+$((start + 1))" "$GAME_LOG" | sed -n 's/.*Keep: the warning told to \([0-9]*\) players.*/\1/p' | tail -n 1)
		[ -n "$told" ] && break
		sleep 0.1
	done
	if [ -z "$told" ]; then
		log "keep: the server did not answer the warning (a binary from before it?): no wait"
	elif [ "$told" = "0" ]; then
		log "keep: nobody in the world to warn: no wait"
	else
		log "keep: $told players warned, the restart in ${WARN} s"
		sleep "$WARN"
	fi
	if ! kill -0 "$pid" 2>/dev/null; then
		log "keep: the server went during the warning: nothing swapped"
		exit 1
	fi
}
warn

rm -f "$SAVED"
touch "$HOLD"
from=$(wc -l < "$GAME_LOG")
log "keep: swapping in ${got:0:16} keeping the sessions: SIGUSR2 to $pid"
kill -USR2 "$pid"
# A server that takes the signal logs it at once, then saves and writes keep.saved, which a slow disk can take past
# 10 s (18 s on 2026-12-22: the script gave up and the server re-exec'd the old binary). No word in 10 s is a binary
# from before keeping sessions.
took() { tail -n +"$from" "$GAME_LOG" | grep -a "Keep: SIGUSR2" > /dev/null; }
for i in $(seq 1 $((SAVE_MAX * 10))); do
	[ -f "$SAVED" ] && break
	[ "$i" -eq 100 ] && ! took && break
	kill -0 "$pid" 2>/dev/null || break
	sleep 0.1
done
if [ ! -f "$SAVED" ]; then
	rm -f "$HOLD"
	rm -f "$DIR/gameserver.bak-$when-pre-swap"
	if took; then
		log "keep: the server took SIGUSR2 but wrote no keep.saved in ${SAVE_MAX} s: nothing swapped; it goes on with the same binary once it has saved"
	else
		log "keep: the server did not answer SIGUSR2 in 10 s (a binary from before keeping sessions?): nothing swapped; swap it the old way"
	fi
	exit 3
fi
held=$(date +%s.%N)
if ! (umask 077 && cd "$DIR" && sqlite3 -bail -readonly -cmd ".timeout 10000" eqoa.db ".backup eqoa.db.bak-$when-pre-swap"); then
	rm -f "$HOLD"
	log "keep: the database could not be copied: nothing swapped (the server goes on with the same binary)"
	exit 1
fi
before=no
if [ -x "$PENDING/before.sh" ]; then
	if (cd "$PENDING" && timeout "$BEFORE_MAX" ./before.sh) > "$SWAP/before-$when.log" 2>&1; then
		log "keep: before.sh done (before-$when.log)"
		before=yes
	else
		log "keep: before.sh FAILED or ran past ${BEFORE_MAX}s (before-$when.log): not swapped, the server goes on with the same binary"
		db_back
		rm -f "$HOLD"
		mv "$PENDING" "$SWAP/failed-keep-$when"
		exit 1
	fi
fi
if ! cp "$PENDING/gameserver" "$DIR/gameserver.swap" || ! mv "$DIR/gameserver.swap" "$DIR/gameserver"; then
	log "keep: could not install the staged binary"
	if [ "$before" = yes ]; then db_back; fi
	rm -f "$HOLD"
	mv "$PENDING" "$SWAP/failed-keep-$when"
	exit 1
fi
rm -f "$HOLD"
log "keep: the new binary is in place after $(awk -v a="$held" -v b="$(date +%s.%N)" 'BEGIN { printf "%.1f", b - a }') s of hold; the server execs into it"
# the new process says what it put back; a binary that never gets that far is rolled back as a cold swap is.
# It builds the characters one after another, slower the more there are: 651 sessions were not back in 60 s on
# 2026-12-27 and a sound binary was rolled back, so the wait is long, and short only when the process has gone
ok=no
for _ in $(seq 1 $((${EQOA_KEEP_RESUME_MAX:-300} * 2))); do
	# not grep -q: it stops at the match, and under pipefail the tail it leaves with more than a pipe's
	# worth of log to write dies of SIGPIPE, so the pipeline fails and a server that came up is rolled
	# back (2026-11-07: 92 KB of dumps followed the line within the second; every player booted)
	if tail -n +"$from" "$GAME_LOG" | grep -a "Keep: .* sessions resumed\|Keep: no sessions resumed" > /dev/null; then
		ok=yes
		break
	fi
	kill -0 "$pid" 2>/dev/null || break
	sleep 0.5
done
if [ "$ok" = yes ] && listening; then
	tail -n +"$from" "$GAME_LOG" | grep -a "Keep: " | tail -4 | while IFS= read -r l; do log "  $l"; done
	if [ -x "$PENDING/after.sh" ]; then
		if (cd "$PENDING" && ./after.sh) > "$SWAP/after-$when.log" 2>&1; then
			log "keep: after.sh done (after-$when.log)"
		else
			log "keep: after.sh FAILED (after-$when.log; the new binary stays)"
		fi
	fi
	mv "$PENDING" "$SWAP/done-keep-$when"
	for pat in "gameserver.bak-*-pre-swap" "eqoa.db.bak-*-pre-swap"; do
		backups=("$DIR"/$pat)
		if (( ${#backups[@]} > 3 )); then
			rm -f -- "${backups[@]:0:${#backups[@]}-3}"
		fi
	done
	log "keep: swapped: ${got:0:16} is running, the sessions kept"
	exit 0
fi
log "keep: the new binary did not come up: the old one goes back (the sessions end)"
sudo -n systemctl stop "$UNIT" || { log "could not stop $UNIT"; exit 1; }
cp -p "$DIR/gameserver.bak-$when-pre-swap" "$DIR/gameserver" || exit 1
if [ "$before" = yes ]; then db_back || exit 1; fi
sudo -n systemctl start "$UNIT"
listening && log "keep: the old binary is back and listening" || log "keep: THE OLD BINARY DOES NOT LISTEN EITHER"
mv "$PENDING" "$SWAP/failed-keep-$when"
exit 1
