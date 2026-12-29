#!/bin/bash
# Moves a running game server to another machine with its players in the world (cmd/gameserver/movekeep.go,
# internal/network/udp/forward.go; the owner, 2026-12-21: "is there a way to move without disconnecting").
# Run on the OLD machine, by the server's own user:
#
#   keep_move.sh prepare    the database copied whole while the game runs; repeat at will, nothing is stopped
#   keep_move.sh move       everyone warned, saved and moved; back on the old machine if the new one does not take them
#
# From the save to the new server's claim the players see the world stand still. Once claimed, the old machine only
# forwards (keep.moved beside the database): leave its server's unit running, for those still on the old address.
#
# Before `move`: the same gameserver build running here and in place there; the configuration, worlds and patches
# there; the new machine's firewall letting this one in over the private network on the game, login and patch ports;
# nothing else writing the database here (stop the other shard, the crons and the tools on it first).
#
# The environment (or a file named by KEEP_MOVE_CONF):
#   DIR        the server's folder here                 NEW_DIR   its folder there
#   NEW        ssh destination                          NEW_IP    its private address
#   OLD_IP     this machine's private address           GAME_PORT
#   CLAIM_PORT a free TCP port here, private network    TCP       ports passed on: "9735:proxy 7000:proxy"
#   PID_CMD    prints the server's PID here             START_CMD starts it there
#   STOP_CMD   stops it there (a move given up)         DBSHIP, NEW_DBSHIP  cmd/dbship here and there
#   EXTRA      small files beside the database to carry over at the move
#   EXTRA_DBS  small SQLite files to carry over at the move, by their full paths, the same there
#   OLD_PORT   the game port here when it is not GAME_PORT
#   ALSO       a JSON list of the forwarders of machines the server was on before this one, still passing players
#              on: [{"peer":"10.12.0.1:10072","token":"..."}] goes into keep.link there (udp/link.go)
#   BUILD      a gameserver to put in place here just before the save (the running one execs into it); without it
#              the running build must be the one there
#   PAIR, ME, OTHER, OTHER_NEW_DIR   two servers moved together, one run of this script each at the same time
#              (one server reads the other's database): an empty folder both use here, the two names, and the
#              other's folder there. Neither claims its players before both can; one given up gives up the other
#   WARN       seconds of warning (60)                  WAIT      seconds from the save to the claim (45)
set -uo pipefail
[ -n "${KEEP_MOVE_CONF:-}" ] && . "$KEEP_MOVE_CONF"
: "${DIR:?}" "${NEW:?}" "${NEW_DIR:?}" "${NEW_IP:?}" "${OLD_IP:?}" "${GAME_PORT:?}" "${CLAIM_PORT:?}" "${PID_CMD:?}" "${START_CMD:?}" "${STOP_CMD:?}" "${DBSHIP:?}" "${NEW_DBSHIP:?}"
WARN=${WARN:-60}
WAIT=${WAIT:-45}
LOG=${GAME_LOG:-$DIR/gameserver.log}
BASE=$DIR/keep-move-base.db
SUMS=$DIR/keep-move-base.sums
CTL=$DIR/.keep-move-ssh
umask 077

T0=$(date +%s.%N)
log() { echo "$(date -u '+%H:%M:%S') [$(awk -v a="$T0" -v b="$(date +%s.%N)" 'BEGIN { printf "%6.2f", b - a }')] $*"; }
fail() { log "FAILED: $*"; [ -n "${PAIR:-}" ] && : > "$PAIR/gaveup.$ME"; exit 1; }
# meet STEP SECONDS: on once the server moving with this one has come as far
meet() {
	[ -n "${PAIR:-}" ] || return 0
	: > "$PAIR/$1.$ME"
	for _ in $(seq 1 $(($2 * 20))); do
		[ -e "$PAIR/gaveup.$OTHER" ] && return 1
		[ -e "$PAIR/$1.$OTHER" ] && return 0
		sleep 0.05
	done
	return 1
}
far() { ssh -o ControlPath="$CTL" "$NEW" "$@"; }
connect() {
	ssh -o ControlMaster=yes -o ControlPath="$CTL" -o ControlPersist=900 -o ConnectTimeout=10 -o BatchMode=yes "$NEW" true || fail "no ssh to $NEW"
	trap 'ssh -o ControlPath="$CTL" -O exit "$NEW" 2>/dev/null' EXIT
}
running_far() { far "[ -e $NEW_DIR/keep.link ] || [ -e $NEW_DIR/eqoa.db-wal ]"; }

prepare() {
	connect
	running_far && fail "$NEW_DIR there has keep.link or an open database: a server has run on it"
	# the server writes and reads times of day by the machine's zone
	[ "$(date +%z)" = "$(far 'date +%z')" ] || fail "the clocks' zones differ: $(date +%Z) here, $(far 'date +%Z') there (timedatectl set-timezone)"
	# the web relay here goes on with the pages open at the move: the server there must know this address for a
	# relay's (auth.relay_addrs), or everyone behind it counts as one player to its rules
	here=$(sed -nE 's/^ *server_ip: *"?([0-9.]+).*/\1/p' "$DIR/config.yaml" | head -1)
	[ -z "$here" ] || far "grep -E '^ *(server_ip|relay_addrs):' $NEW_DIR/config.yaml" | grep -F "\"$here\"" >/dev/null ||
		fail "auth.relay_addrs in $NEW_DIR/config.yaml there lacks this machine's address: \"$here\""
	rm -f "$BASE" "$BASE"-* "$SUMS"
	# one step, one read of the database as it stood: the shell's .backup steps through it and starts over at a
	# write by the game, for good on a busy server (2026-12-21)
	python3 - "$DIR/eqoa.db" "$BASE" <<'P' || fail "the database copy"
import sqlite3, sys
src = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True, timeout=10)
dst = sqlite3.connect(sys.argv[2])
src.backup(dst, pages=-1)
dst.close()
P
	log "copied here"
	"$DBSHIP" sums "$BASE" "$SUMS" || fail "the sums"
	zstd -q -3 -T0 -c "$BASE" | far "umask 077; zstd -dqf -o $NEW_DIR/eqoa.db.part && mv $NEW_DIR/eqoa.db.part $NEW_DIR/eqoa.db" || fail "the copy there"
	[ "$(sha256sum < "$BASE")" = "$(far "sha256sum < $NEW_DIR/eqoa.db")" ] || fail "the copy there differs"
	rm -f "$BASE"
	log "prepared: the whole database is there"
}

# give_up tells the forwarder the sessions stay here; it takes them back by itself in $WAIT seconds otherwise.
give_up() {
	log "GIVING UP: $*"
	[ -n "${PAIR:-}" ] && : > "$PAIR/gaveup.$ME"
	far "$STOP_CMD" >/dev/null 2>&1
	python3 - "$OLD_IP" "$CLAIM_PORT" "$TOKEN" <<'E'
import json, socket, sys
try:
    s = socket.create_connection((sys.argv[1], int(sys.argv[2])), 2)
    s.sendall((json.dumps({"token": sys.argv[3], "op": "abort", "written": "0001-01-01T00:00:00Z"}) + "\n").encode())
    print("the forwarder:", s.recv(400).decode().strip())
except OSError as e:
    print("the forwarder:", e)
E
	far "rm -f $NEW_DIR/keep.link $NEW_DIR/keep.ready $NEW_DIR/keep-sessions.json"
	for _ in $(seq 1 240); do
		if tail -n +"$from" "$LOG" | grep -a "Keep: .* sessions resumed" >/dev/null; then
			tail -n +"$from" "$LOG" | grep -a "Keep: .* sessions resumed" | cut -c21-
			log "the players are back HERE; nothing has moved"
			exit 1
		fi
		sleep 0.25
	done
	log "NO RESUME HERE EITHER: look at $LOG"
	exit 2
}

move() {
	connect
	[ -s "$SUMS" ] || fail "prepare first"
	running_far && fail "$NEW_DIR there has keep.link or an open database: a server has run on it since prepare"
	[ -e "$DIR/keep.moved" ] && fail "this server has moved already"
	pid=$(eval "$PID_CMD")
	[ -n "$pid" ] && kill -0 "$pid" || fail "no server here"
	build=${BUILD:-/proc/$pid/exe}
	[ "$(sha256sum < "$build")" = "$(far "sha256sum < $NEW_DIR/gameserver")" ] || fail "the build there is not $build"
	[ "$(sha256sum < "/proc/$pid/exe")" = "$(sha256sum < "$DIR/gameserver")" ] || fail "the build on disk here is not the one running"
	skew=$(( $(date +%s) - $(far date +%s) ))
	[ "${skew#-}" -le 2 ] || fail "the clocks are $skew s apart"

	TOKEN=$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n')
	tcp=""
	for p in ${TCP:-}; do
		tcp+="${tcp:+,}{\"listen\":\":${p%%:*}\",\"to\":\"$NEW_IP:${p%%:*}\",\"proxy\":$([ "${p#*:}" = proxy ] && echo true || echo false)}"
	done
	pair=""
	[ -n "${ALSO:-}" ] && pair=",\"also\":$ALSO"
	[ -n "${PAIR:-}" ] && pair+=",\"ready\":\"$NEW_DIR/keep.ready\",\"with\":\"$OTHER_NEW_DIR/keep.ready\""
	far "rm -f $NEW_DIR/keep.ready; umask 077; cat > $NEW_DIR/keep.link" <<<"{\"peer\":\"$OLD_IP:${OLD_PORT:-$GAME_PORT}\",\"claim\":\"$OLD_IP:$CLAIM_PORT\",\"token\":\"$TOKEN\"$pair}" || fail "keep.link"
	if [ "$WARN" -gt 0 ]; then
		kill -USR1 "$pid"
		log "everyone warned; $WARN s"
		sleep "$WARN"
	fi
	if ! meet ready 120; then
		far "rm -f $NEW_DIR/keep.link"
		fail "the server moving with this one is not ready; nothing was stopped here"
	fi
	if [ -n "${BUILD:-}" ]; then
		cp -p "$DIR/gameserver" "$DIR/gameserver.before-move" && cp "$BUILD" "$DIR/gameserver.swap" && mv "$DIR/gameserver.swap" "$DIR/gameserver" || fail "the build could not be put in place"
	fi
	echo "{\"to\":\"$NEW_IP:$GAME_PORT\",\"listen\":\"$OLD_IP:$CLAIM_PORT\",\"token\":\"$TOKEN\",\"wait\":\"${WAIT}s\",\"tcp\":[$tcp]}" > "$DIR/keep.move"
	from=$(($(wc -l < "$LOG") + 1))
	T0=$(date +%s.%N)
	kill -USR2 "$pid"
	for _ in $(seq 1 200); do
		tail -n +"$from" "$LOG" | grep -a "Forward: holding" >/dev/null && break
		sleep 0.05
	done
	if ! tail -n +"$from" "$LOG" | grep -a "Forward: holding" >/dev/null; then
		rm -f "$DIR/keep.move"
		give_up "the server here did not become the forwarder in 10 s"
	fi
	log "saved; $(tail -n +"$from" "$LOG" | grep -a "Forward: holding" | cut -c21-)"

	meet saved 15 || give_up "the server moving with this one was not saved"
	# the old process is gone: what is left in the write-ahead log goes into the file, and nothing else may hold it
	r=$(sqlite3 -bail -cmd ".timeout 3000" "$DIR/eqoa.db" "PRAGMA wal_checkpoint(TRUNCATE);" 2>&1)
	[ "${r%%|*}" = 0 ] || give_up "the write-ahead log: $r"
	[ -s "$DIR/eqoa.db-wal" ] && give_up "something else has the database open"
	got=$("$DBSHIP" send "$DIR/eqoa.db" "$SUMS" | far "$NEW_DBSHIP apply $NEW_DIR/eqoa.db") || give_up "the database"
	[ "$got" = ok ] || give_up "the database there: $got"
	log "the database is there, checked whole"
	for f in ${EXTRA_DBS:-}; do
		sqlite3 -bail "$f" ".backup $CTL.extra" && far "umask 077; cat > $f.part && rm -f $f-wal $f-shm && mv $f.part $f" < "$CTL.extra" || give_up "$f"
		rm -f "$CTL.extra"
	done
	for f in ${EXTRA:-}; do
		far "umask 077; cat > $NEW_DIR/$f" < "$DIR/$f" || give_up "$f"
	done
	zstd -q -1 -c "$DIR/keep-sessions.json" | far "umask 077; zstd -dqf -o $NEW_DIR/keep-sessions.json && : > $NEW_DIR/keep-move.mark" || give_up "the sessions"
	far "touch $NEW_DIR/gameserver.log; wc -l < $NEW_DIR/gameserver.log" > "$CTL.from"
	meet copied 40 || give_up "the server moving with this one was not copied"
	far "$START_CMD" || give_up "the server there did not start"
	log "the server there is starting"
	n=$(($(cat "$CTL.from") + 1))
	rm -f "$CTL.from"
	# one far loop rather than a connection a look
	far "for i in \$(seq 1 $((WAIT * 5))); do l=\$(tail -n +$n $NEW_DIR/gameserver.log | grep -aE 'Link: (claimed|the sessions were not|.*not serving)|FATAL|panic:' | head -1); [ -n \"\$l\" ] && { echo \"\$l\"; break; }; sleep 0.2; done" > "$CTL.said"
	said=$(cat "$CTL.said")
	rm -f "$CTL.said"
	case $said in
	*"Link: claimed"*) log "$(cut -c21- <<<"$said")" ;;
	*) [ -e "$DIR/keep.moved" ] || give_up "the server there: ${said:-nothing said}" ;;
	esac
	[ -e "$DIR/keep.moved" ] || give_up "it says claimed, the forwarder does not"
	far "for i in \$(seq 1 600); do l=\$(tail -n +$n $NEW_DIR/gameserver.log | grep -a 'Keep: .* sessions resumed'); [ -n \"\$l\" ] && { echo \"\$l\"; break; }; sleep 0.2; done" | cut -c21-
	log "MOVED: the players are on $NEW; this machine forwards"
}

case ${1:-} in
prepare) prepare ;;
move) move ;;
*) sed -n '2,30p' "$0"; exit 1 ;;
esac
