package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The New Year's ball drop at Freeport's tea garden (jibrish, 2026-12-27: "This
// needs to sync up to real time, and do the count down for each major time zone
// on new years eve ... as [near] times square as possible ... When the ball
// drops, fireworks need to go off around the area").
//
// The server keeps the time: which midnight is next (newYearZones, by their
// offsets from UTC on January 1) off its own clock, and says it in the chat:
// to everyone ten minutes before and at midnight, to those at the show the last
// minute and the last ten seconds, one by one. A client that draws the show
// (protocol.OpcodeParty) is told the server's clock and both the last drop and
// the next, once a minute and at each change, and draws the ball, its clock and
// the fireworks by them, so every screen shows the same second. Any other (a
// PS2) sees the tower's launchers, NPCs named PartyLauncher, set off the spell
// visuals: one each second of the last ten, in place of the ball it cannot
// draw, then all of them together as the year turns (jibrish, 2026-12-28: "do
// the fixes for ps2"). NewYearKeeper tells anyone who asks which midnight is
// next and how far off, for one who sees no clock, and Bard Egrain's toast is
// said in the chat, for one who hears no song. A restart loses nothing: all of
// it follows from the clock.
//
// The show is table newyearshow's (database/newyear.go), while its season is
// on; #newyear test rehearses one drop, season on or off, told to those near.

// PartyLauncher is the name of the NPCs the fireworks go up from for a client
// that draws none of its own.
const PartyLauncher = "Firework Launcher"

// PartyApprentice is the name of the gnomes inside the garden's court, whose walls
// hide the launchers in the street: they go off for a client that draws no show
// alone.
const PartyApprentice = "Fuse Apprentice"

// NewYearKeeper is the name of the NPC who tells the time left.
const NewYearKeeper = "Timekeeper Tock"

// newYearZones is the midnights the ball drops for, east to west, those of the
// United States alone (jibrish, 2026-12-29: "only USA time zones"): the minutes
// each is ahead of UTC on January 1.
var newYearZones = []struct {
	Name    string
	Minutes int
}{
	{"New York", -5 * 60}, {"Chicago", -6 * 60}, {"Denver", -7 * 60}, {"Los Angeles", -8 * 60}, {"Anchorage", -9 * 60}, {"Honolulu", -10 * 60},
}

// newYearHome is whose New Year a GM's rehearsal rings in, in the chat and on the
// signs (jibrish, 2026-12-27: "Happy New Year, Slagbreath!"); on the night it is
// the place whose midnight it is.
const newYearHome = "Slagbreath"

// newYearDrop is one midnight.
type newYearDrop struct {
	At   time.Time
	Name string
	Year int
	Test bool // a GM's rehearsal: told to those near alone
}

// newYearDrops is the last midnight at or before now and the next after it.
// The last is zero when it was more than a day ago.
func newYearDrops(now time.Time) (last, next newYearDrop) {
	for y := now.UTC().Year(); y <= now.UTC().Year()+1; y++ {
		for _, z := range newYearZones {
			d := newYearDrop{At: time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(z.Minutes) * time.Minute), Name: z.Name, Year: y}
			if d.At.After(now) {
				return last, d
			}
			if now.Sub(d.At) < 24*time.Hour {
				last = d
			}
		}
	}
	return last, next // not reached: next year's is always ahead
}

const (
	newYearTick     = 200 * time.Millisecond
	newYearRefresh  = 5 * time.Second
	newYearResend   = time.Minute
	newYearLate     = 3 * time.Second         // a line later than this is not said
	newYearFinale   = 2 * time.Minute         // how long the launchers go on
	newYearVolley   = 2500 * time.Millisecond // between two volleys
	newYearOpening  = 20 * time.Second        // how long every launcher goes at once, for a client that draws no show
	newYearTestMost = 600                     // a rehearsal's longest countdown, seconds
)

var newYearGold = [3]uint8{255, 215, 90}

// NewYear runs the show.
type NewYear struct {
	db *database.SQLiteDB
	gw *entity.World
	sm *session.Manager

	mu       sync.Mutex
	show     *database.NewYearShow
	test     newYearDrop // a rehearsal, zero none
	was      time.Time   // the last tick's time
	read     time.Time
	sent     time.Time
	body     []byte // the last show sent, its clock left out
	volleyed time.Time
	pops     *popBook  // who popped whom (partypopper.go)
	open     bool      // the quests are: the season is on, or theirs alone, whatever is rehearsed
	shut     time.Time // since when it is off, zero while it is on
	volley   int
}

var newYear atomic.Pointer[NewYear]

// NewNewYear makes the show over db; Start sets it running.
func NewNewYear(db *database.SQLiteDB, gw *entity.World, sm *session.Manager) *NewYear {
	return &NewYear{db: db, gw: gw, sm: sm, pops: newPopBook(db)}
}

// Start runs the show on a goroutine of its own, for the server's life.
func (n *NewYear) Start() {
	newYear.Store(n)
	go func() {
		for now := range time.Tick(newYearTick) {
			n.Tick(now)
		}
	}()
}

// drops is the last drop and the next with a rehearsal counted. Called with mu held.
func (n *NewYear) drops(now time.Time) (last, next newYearDrop) {
	last, next = newYearDrops(now)
	if t := n.test; !t.At.IsZero() {
		if t.At.After(now) {
			next = t
		} else {
			last = t
		}
	}
	return last, next
}

// Tick is one look at the clock: what fell due since the last is said and done.
func (n *NewYear) Tick(now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	was := n.was
	n.was = now
	if n.read.IsZero() || now.Sub(n.read) >= newYearRefresh {
		n.read = now
		if !n.test.At.IsZero() && now.Sub(n.test.At) > 2*newYearFinale {
			n.test = newYearDrop{}
		}
		s, err := n.db.NewYearShow(n.test.At.IsZero())
		if err != nil {
			log.Printf("NewYear: %v", err)
		} else {
			n.show = s
			if !n.test.At.IsZero() { // a rehearsal's show says nothing of the season
				s, err = n.db.NewYearShow(true)
			}
			if err == nil {
				n.open = s != nil
				if !n.open {
					if n.open, err = n.db.SeasonActive(database.NewYearQuestSeason); err != nil {
						log.Printf("NewYear: %v", err)
					}
				}
				if n.open {
					n.shut = time.Time{}
				} else if n.shut.IsZero() {
					n.shut = now
				}
			}
		}
	}
	if n.show != nil && !was.IsZero() {
		last, next := n.drops(was)
		for _, l := range newYearLines {
			d := next
			if l.before < 0 {
				d = last
			}
			at := d.At.Add(-l.before)
			if at.After(was) && !at.After(now) && now.Sub(at) < newYearLate {
				n.say(l, d)
				if l.before > 0 && l.before <= 10*time.Second {
					n.flash(int(l.before / time.Second))
				}
			}
		}
		if !next.At.After(now) {
			last = next
		}
		if since := now.Sub(last.At); !last.At.IsZero() && since >= 0 && since < newYearFinale && now.Sub(n.volleyed) >= newYearVolley {
			n.volleyed = now
			n.launch(since < newYearOpening)
		}
	}
	n.tell(now)
}

// newYearLine is a line of the countdown: how long before midnight (less than
// none, after it), whom it is told (everyone in the game, or those at the show) and its words ({place} and {year}
// filled in).
type newYearLine struct {
	before time.Duration
	all    bool
	text   string
}

var newYearLines = func() []newYearLine {
	l := []newYearLine{
		{10 * time.Minute, true, "The ball drops for {place} in 10 minutes! Join the crowd at Muniel's Tea Garden in Freeport."},
		{5 * time.Minute, false, "Five minutes to midnight in {place}!"},
		{time.Minute, false, "The ball is dropping! One minute to midnight in {place}!"},
		{30 * time.Second, false, "30 seconds!"},
	}
	for s := 10; s > 0; s-- {
		l = append(l, newYearLine{time.Duration(s) * time.Second, false, strconv.Itoa(s) + "!"})
	}
	return append(l, newYearLine{0, true, "Happy New Year, {place}! Welcome to {year}!"},
		newYearLine{-5 * time.Second, false, "Bard Egrain raises a glass: \"To old friends, and to the new ones we made this year!\""},
		newYearLine{-10 * time.Second, false, "Bard Egrain: \"To every camp we held, and every corpse run we survived!\""},
		newYearLine{-15 * time.Second, false, "Bard Egrain: \"Now sing, all of you! Happy New Year, {place}!\""})
}()

// say tells a line to those it is for.
func (n *NewYear) say(l newYearLine, d newYearDrop) {
	text := strings.NewReplacer("{place}", d.Name, "{year}", strconv.Itoa(d.Year)).Replace(l.text)
	told, all, at := 0, l.all && !d.Test, n.show
	to := n.near(at)
	if all {
		to = to[:0]
		n.gw.EachSessionPlayer(func(s *session.Session, _ *entity.Player) { to = append(to, s) })
	}
	for _, s := range to {
		SendColoredChat(s, text, newYearGold[0], newYearGold[1], newYearGold[2])
		told++
	}
	if l.before == 0 || l.before >= time.Minute {
		log.Printf("NewYear: %q to %d", text, told)
	}
}

// drawsNoShow is whether a session's client draws none of the show: a PS2.
func drawsNoShow(s *session.Session) bool { return s.PartyLayout() == 0 }

// flash is a second of the last ten for a client that draws no ball: one
// launcher's visual and one apprentice's, the next ones' each second.
func (n *NewYear) flash(second int) {
	for _, name := range []string{PartyLauncher, PartyApprentice} {
		if at := n.gw.NamedNPCs(name, n.show.World); len(at) > 0 {
			n.gw.VisualFor(at[second%len(at)], partyFireworks[second%len(partyFireworks)].FX, drawsNoShow)
		}
	}
}

// near is the sessions of those at the show.
func (n *NewYear) near(at *database.NewYearShow) (to []*session.Session) {
	n.gw.EachSessionPlayer(func(s *session.Session, p *entity.Player) {
		if p.World == at.World && p.Instance == 0 && math.Hypot(float64(p.X-at.X), float64(p.Z-at.Z)) <= float64(at.Radius) {
			to = append(to, s)
		}
	})
	return to
}

// launch is a volley: the next launcher's visual, fire, frost and venom in
// turn; for a client that draws no show an apprentice's with it, and with every all
// of both.
func (n *NewYear) launch(every bool) {
	at := n.gw.NamedNPCs(PartyLauncher, n.show.World)
	if len(at) == 0 {
		return
	}
	i := n.volley
	n.volley++
	id := at[(i*3)%len(at)]
	n.gw.NPCVisual(id, id, 0, partyFireworks[i%len(partyFireworks)].FX)
	inside := n.gw.NamedNPCs(PartyApprentice, n.show.World)
	if !every {
		if len(inside) > 0 {
			n.gw.VisualFor(inside[i%len(inside)], partyFireworks[i%len(partyFireworks)].FX, drawsNoShow)
		}
		return
	}
	for j, other := range append(at, inside...) {
		if other != id {
			n.gw.VisualFor(other, partyFireworks[(i+j)%len(partyFireworks)].FX, drawsNoShow)
		}
	}
}

// newYearLeft is a time to go in words, by its two largest units.
func newYearLeft(d time.Duration) string {
	unit := func(n int, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return strconv.Itoa(n) + " " + name + "s"
	}
	s := max(1, int((d+time.Second-1)/time.Second))
	days, hours, minutes := s/86400, s/3600%24, s/60%60
	var parts []string
	switch {
	case days > 0:
		parts = append(parts, unit(days, "day"))
		if hours > 0 {
			parts = append(parts, unit(hours, "hour"))
		}
	case hours > 0:
		parts = append(parts, unit(hours, "hour"))
		if minutes > 0 {
			parts = append(parts, unit(minutes, "minute"))
		}
	case minutes > 0:
		parts = append(parts, unit(minutes, "minute"))
		if s < 600 && s%60 > 0 {
			parts = append(parts, unit(s%60, "second"))
		}
	default:
		parts = append(parts, unit(s, "second"))
	}
	return strings.Join(parts, " and ")
}

// keeperWords is what NewYearKeeper says at now, "" while there is no show.
func (n *NewYear) keeperWords(now time.Time) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.show == nil {
		return ""
	}
	_, next := n.drops(now)
	if next.At.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s: The next midnight is in %s, %s from now. Stay close, and watch the sparks when I count down from ten!",
		NewYearKeeper, next.Name, newYearLeft(next.At.Sub(now)))
}

// newYearTalk is a talk to npc: the time left when it is NewYearKeeper and the
// show is on, else false. To Muniel, one out of poppers is given more first and
// the talk goes on (partypopper.go).
func (h *InteractHandler) newYearTalk(sess *session.Session, p *entity.Player, npc *entity.NPC) bool {
	n := newYear.Load()
	if n == nil || npc == nil || npc.Dead {
		return false
	}
	if npc.Name == munielName {
		n.refillPoppers(sess, p, h.gameWorld)
	}
	if npc.Name != NewYearKeeper {
		return false
	}
	words := n.keeperWords(time.Now())
	if words == "" {
		return false
	}
	forgetDialogs(p)
	for _, part := range splitSay(words, questBoxChars) {
		SendDialogueBox(sess, 0, part)
	}
	return true
}

// tell sends the show to the clients that draw it, when it changed and once a
// minute. Called with mu held.
func (n *NewYear) tell(now time.Time) {
	body := n.encode(now)
	still := append([]byte(nil), body...)
	if len(still) > partyClockAt+8 {
		clear(still[partyClockAt : partyClockAt+8])
	}
	if string(still) == string(n.body) && (now.Sub(n.sent) < newYearResend || n.show == nil) {
		return
	}
	n.body, n.sent = still, now
	if n.sm == nil {
		return
	}
	n.sm.ForEach(func(sess *session.Session) bool {
		if sess.PartyLayout() != 0 && sess.CharacterInWorld() {
			queueReliable(sess, protocol.OpcodePartyData, body)
		}
		return true
	})
}

// partyClockAt is where the show's message holds the server's clock.
const partyClockAt = 2 + 1 + 1 + 1 + 6*4

// encode is the show's message (protocol.OpcodePartyData, kind 1).
func (n *NewYear) encode(now time.Time) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodePartyData))
	s := n.show
	if s == nil {
		return append(b, 1, 0)
	}
	f := func(v ...float32) {
		for _, x := range v {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
		}
	}
	b = append(b, 1, 1, s.World)
	f(s.X, s.Y, s.Z, s.Low, s.High, s.Radius)
	b = binary.LittleEndian.AppendUint64(b, uint64(now.UnixMilli()))
	last, next := n.drops(now)
	year := next.Year
	if !last.At.IsZero() {
		year = last.Year
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(year))
	for _, d := range []newYearDrop{last, next} {
		at := uint64(0)
		if !d.At.IsZero() {
			at = uint64(d.At.UnixMilli())
		}
		b = binary.LittleEndian.AppendUint64(b, at)
		b = append(b, byte(len(d.Name)))
		b = append(b, d.Name...)
	}
	b = append(b, byte(len(s.Spots)))
	for _, p := range s.Spots {
		f(p[0], p[1], p[2])
	}
	b = append(b, byte(len(s.Signs)))
	for _, g := range s.Signs {
		f(g[0], g[1], g[2], g[3]*math.Pi/180, g[4], g[5])
	}
	return b
}

// SendPartyOffer offers the session's client the show.
func SendPartyOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeParty, build(protocol.OpcodeParty, 3, func(w *buffer.Writer) { w.WriteByte(1) }))
}

// PartyHandler takes a client's answer to the offer.
type PartyHandler struct{}

// NewPartyHandler makes it.
func NewPartyHandler() *PartyHandler { return &PartyHandler{} }

// RegisterHandlers registers the answer.
func (h *PartyHandler) RegisterHandlers(r *Registry) { r.Register(protocol.OpcodeParty, h.Handle) }

// Handle makes the answer the session's: on, the show goes at once, and what
// is left of the player's champagne.
func (h *PartyHandler) Handle(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 {
		return nil
	}
	sess.SetParty(min(data[0], 1))
	if data[0] == 0 {
		return nil
	}
	if n := newYear.Load(); n != nil {
		n.mu.Lock()
		body := n.encode(time.Now())
		on := n.show != nil
		n.mu.Unlock()
		if on {
			queueReliable(sess, protocol.OpcodePartyData, body)
		}
	}
	return nil
}

// newYearSeason is the event's season (gmseasons); newYearAdmin the account level
// that turns it.
const (
	newYearSeason = database.NewYearSeason
	newYearAdmin  = 2
)

// newYearUsage is #newyear's line in #help.
const newYearUsage = "#newyear [on|off|quest on|quest off|test [seconds]|stop]"

// newYearCommand is #newyear: when the next drop is; test, a rehearsal of the
// drop in so many seconds (75), the season on or off; stop, it is called off;
// on and off, an admin's: the season's switch, and with it the whole event, the
// ball drop, its NPCs and lights, Muniel's quests and the poppers (jibrish,
// 2026-12-28: "only turn it on when we wish? Tie it to the other command").
// quest on and off, an admin's too: the quests, the poppers and their NPCs with
// no ball drop (database.NewYearQuestSeason); off ends these as well.
func (h *ChatHandler) newYearCommand(sess *session.Session, args []string) {
	n := newYear.Load()
	if n == nil {
		h.gmReply(sess, "#newyear: not running")
		return
	}
	now := time.Now()
	if len(args) == 0 {
		n.mu.Lock()
		_, next := n.drops(now)
		state := "off (its season is off, or no newyearshow row)"
		switch {
		case n.show != nil:
			state = "on"
		case n.open:
			state = "the quests alone are on, no ball drop"
		}
		n.mu.Unlock()
		h.gmReply(sess, fmt.Sprintf("#newyear: %s, next %s at %s UTC (in %s)", state,
			next.Name, next.At.UTC().Format("Jan 2 15:04:05"), next.At.Sub(now).Round(time.Second)))
		return
	}
	switch strings.ToLower(args[0]) {
	case "on", "off", "quest", "quests":
		quests := strings.HasPrefix(strings.ToLower(args[0]), "quest")
		turn := args[0]
		if quests {
			turn = ""
			if len(args) > 1 {
				turn = args[1]
			}
		}
		on := strings.EqualFold(turn, "on")
		if !on && !strings.EqualFold(turn, "off") {
			h.gmReply(sess, "Usage: "+newYearUsage)
			return
		}
		level := 0
		if h.access != nil {
			level, _ = h.access.AccessLevel(sess.AccountID())
		}
		e := Triggers()
		switch {
		case level < newYearAdmin:
			h.gmReply(sess, "#newyear: only an admin turns the event on or off")
			return
		case e == nil:
			h.gmReply(sess, "#newyear: the seasons are not running")
			return
		}
		whole, err := n.db.SeasonActive(newYearSeason)
		if err != nil {
			h.gmReply(sess, fmt.Sprintf("#newyear: %v", err))
			return
		}
		if quests && whole {
			h.gmReply(sess, "#newyear: the whole event is on, its quests with it; #newyear off ends all of it")
			return
		}
		if on {
			if ok, err := n.db.HasNewYearShow(); err != nil || !ok {
				h.gmReply(sess, "#newyear: nothing to turn on: its data is not in this database (tools/new_year_20261227.py)")
				return
			}
		}
		by := fmt.Sprintf("account %d", sess.AccountID())
		if p := h.gameWorld.SessionPlayer(sess); p != nil {
			by = p.Name
		}
		// the quests' own season goes off with the whole, or off would leave
		// them; after the whole is on, that they never close between
		line := ""
		if !quests {
			line = e.TurnSeason(newYearSeason, on, by)
		}
		if alone, err := n.db.SeasonActive(database.NewYearQuestSeason); quests || err != nil || alone {
			want := quests && on
			did := e.TurnSeason(database.NewYearQuestSeason, want, by)
			switch is, err := n.db.SeasonActive(database.NewYearQuestSeason); {
			case err != nil || is != want: // it says why
				line = strings.TrimPrefix(line+"; "+did, "; ")
			case quests && on:
				line = "Muniel's quests, the poppers and their NPCs are ON, with no ball drop"
			case quests:
				line = "Muniel's quests, the poppers and their NPCs are OFF"
			}
		}
		h.gmReply(sess, "#newyear: "+line)
		n.mu.Lock()
		n.read = time.Time{} // looked at on the next tick
		n.mu.Unlock()
	case "test":
		secs := 75
		if len(args) > 1 {
			v, err := strconv.Atoi(args[1])
			if err != nil || v < 5 || v > newYearTestMost {
				h.gmReply(sess, fmt.Sprintf("Usage: %s, 5 to %d seconds", newYearUsage, newYearTestMost))
				return
			}
			secs = v
		}
		s, err := n.db.NewYearShow(false)
		if err != nil || s == nil {
			h.gmReply(sess, "#newyear: no show to rehearse (newyearshow)")
			return
		}
		n.mu.Lock()
		_, next := newYearDrops(now)
		n.show, n.read = s, now
		n.test = newYearDrop{At: now.Add(time.Duration(secs) * time.Second), Name: newYearHome, Year: next.Year, Test: true}
		n.mu.Unlock()
		h.gmReply(sess, fmt.Sprintf("#newyear: a rehearsal, midnight in %d seconds, told to those at the show alone", secs))
	case "stop":
		n.mu.Lock()
		n.test, n.read = newYearDrop{}, time.Time{}
		n.mu.Unlock()
		h.gmReply(sess, "#newyear: the rehearsal is called off")
	default:
		h.gmReply(sess, "Usage: "+newYearUsage)
	}
}
