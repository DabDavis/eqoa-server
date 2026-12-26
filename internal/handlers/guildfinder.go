package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// guildfinder.go: the guild list players browse and apply to (petition 7153:
// "a looking for guild or guild list that lets you apply to one"). Every guild
// is listed unless its officers turn applications off, with its members, how
// many are on and a recruiting message its officers may set (not its charter,
// which is for its members). Those of GuildOfficerRank and up, who may invite,
// see the applications and answer them, whether the applicant is on or not.
// The commands, typed as chat (a PS2's as "/t guilds", "/t apply <guild>"):
//
//	/guilds                     the list
//	/apply <guild>              asks to join
//	/unapply <guild>            takes an application back
//	/applications               yours, or (an officer) your guild's
//	/gaccept, /gdecline <name>  answers one (officers)
//	/guildad [text|off|on]      the guild's message, or applications off (officers)
//
// A client with the list's window (protocol.OpcodeGuildFinder) gets that in
// place of the lines /guilds and /applications say.

// guildFinderStore is where the list's messages and applications are kept:
// database.SQLiteDB.
type guildFinderStore interface {
	GuildRecruits() (map[uint32]database.GuildRecruit, error)
	SetGuildRecruit(id uint32, r database.GuildRecruit) error
	AddGuildApplication(id, player uint32) (bool, error)
	GuildApplications(id uint32) ([]database.GuildApplication, error)
	CharacterApplications(player uint32) ([]database.GuildApplication, error)
	GuildApplicationCounts() (map[uint32]int, error)
	RemoveGuildApplication(id, player uint32) (bool, error)
	RemoveCharacterApplications(player uint32) error
}

const (
	// guildApplyMost is how many applications a character may have waiting.
	guildApplyMost = 3
	// guildAdMaxUnits is the longest recruiting message.
	guildAdMaxUnits = 200
	// guildListLines is how many guilds /guilds shows.
	guildListLines = 20
)

// guildCommandWords are the list's commands.
var guildCommandWords = map[string]bool{
	"guilds": true, "apply": true, "unapply": true, "applications": true, "gaccept": true, "gdecline": true, "guildad": true,
}

// SetFinder gives the guild list its store, and tells the world how many
// applications wait on each guild.
func (h *GuildHandler) SetFinder(s guildFinderStore) {
	h.finder = s
	guildWindows.Store(s != nil)
	h.applicantsChanged()
}

func (h *GuildHandler) applicantsChanged() {
	if h.finder == nil || h.gameWorld == nil {
		return
	}
	counts, err := h.finder.GuildApplicationCounts()
	if err != nil {
		log.Printf("Guild: %v", err)
		return
	}
	h.gameWorld.SetGuildApplicants(counts)
}

// FinderCommand runs the list command word (guildCommandWords), rest what
// followed it.
func (h *GuildHandler) FinderCommand(sess *session.Session, p *entity.Player, word, rest string) {
	if h.finder == nil || h.gameWorld == nil {
		SendErrorMessage(sess, "This server keeps no guild list.")
		return
	}
	rest = strings.TrimSpace(rest)
	var err error
	switch word {
	case "guilds":
		if sess.GuildWindow() {
			err = h.sendFinder(sess, p, true)
		} else {
			err = h.finderList(sess, p)
		}
	case "apply":
		if rest == "" && sess.GuildWindow() {
			err = h.sendFinder(sess, p, true)
		} else {
			err = h.finderApply(sess, p, rest)
		}
	case "unapply":
		err = h.finderUnapply(sess, p, rest)
	case "applications":
		if sess.GuildWindow() {
			err = h.sendFinder(sess, p, true)
		} else {
			err = h.finderApplications(sess, p)
		}
	case "gaccept":
		err = h.finderAnswer(sess, p, rest, true)
	case "gdecline":
		err = h.finderAnswer(sess, p, rest, false)
	case "guildad":
		err = h.finderAd(sess, p, rest)
	}
	if err != nil {
		log.Printf("Guild: %s's /%s: %v", p.Name, word, err)
		SendErrorMessage(sess, "That did not work; tell a GM.")
	}
}

func (h *GuildHandler) finderList(sess *session.Session, p *entity.Player) error {
	recruits, err := h.finder.GuildRecruits()
	if err != nil {
		return err
	}
	mine, err := h.finder.CharacterApplications(entity.GuildMemberID(p))
	if err != nil {
		return err
	}
	applied := map[uint32]bool{}
	for _, a := range mine {
		applied[a.GuildID] = true
	}
	var lines []string
	for _, g := range h.gameWorld.GuildSummaries() {
		r := recruits[g.ID]
		if r.Closed {
			continue
		}
		line := fmt.Sprintf("  %s: %s, %d on, led by %s", g.Name, guildCount(g.Members, "member"), g.Online, g.Leader)
		if applied[g.ID] {
			line += " (applied)"
		}
		if r.Message != "" {
			line += " - " + shownTo(sess, chatLine(r.Message, guildAdMaxUnits))
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		SendClientMessage(sess, "No guild is taking applications.")
		return nil
	}
	SendClientMessage(sess, "Guilds taking applications. Apply with /apply <guild> (on a PS2: /t apply <guild>):")
	for i, l := range lines {
		if i == guildListLines {
			SendClientMessage(sess, fmt.Sprintf("  ...and %d more.", len(lines)-i))
			break
		}
		SendClientMessage(sess, l)
	}
	return nil
}

// finderGuild is the guild name names, or an error line said and nil.
func (h *GuildHandler) finderGuild(sess *session.Session, name string) *entity.Guild {
	g, n := h.gameWorld.GuildNamed(name)
	switch {
	case g != nil:
		return g
	case n > 1:
		SendErrorMessage(sess, "More than one guild begins with "+name+": type more of its name.")
	default:
		SendErrorMessage(sess, "No guild is called "+name+". /guilds lists them.")
	}
	return nil
}

func (h *GuildHandler) finderApply(sess *session.Session, p *entity.Player, name string) error {
	if h.gameWorld.GuildOf(p) != nil {
		SendErrorMessage(sess, "You are in a guild already: leave it before applying to another.")
		return nil
	}
	if name == "" {
		SendErrorMessage(sess, "Usage: /apply <guild>. /guilds lists them.")
		return nil
	}
	g := h.finderGuild(sess, name)
	if g == nil {
		return nil
	}
	recruits, err := h.finder.GuildRecruits()
	if err != nil {
		return err
	}
	if recruits[g.ID].Closed {
		SendErrorMessage(sess, g.Name+" is not taking applications.")
		return nil
	}
	id := entity.GuildMemberID(p)
	mine, err := h.finder.CharacterApplications(id)
	if err != nil {
		return err
	}
	for _, a := range mine {
		if a.GuildID == g.ID {
			SendClientMessage(sess, "You have applied to "+g.Name+" already.")
			return nil
		}
	}
	if len(mine) >= guildApplyMost {
		SendErrorMessage(sess, fmt.Sprintf("You have %d applications waiting: take one back first (/unapply <guild>).", len(mine)))
		return nil
	}
	added, err := h.finder.AddGuildApplication(g.ID, id)
	if err != nil || !added {
		return err
	}
	h.applicantsChanged()
	log.Printf("Guild: %s applies to %q", p.Name, g.Name)
	told := 0
	for _, o := range h.gameWorld.GuildMembers(g.ID) {
		if o.GuildRank < entity.GuildOfficerRank {
			continue
		}
		if os := h.gameWorld.FindSessionByEntityID(o.ServerID); os != nil {
			SendClientMessage(os, fmt.Sprintf("%s (level %d %s %s) asks to join %s: /gaccept %s or /gdecline %s (on a PS2: /t gaccept %s).",
				p.Name, p.Level, entity.RaceName(p.Race), entity.ClassName(p.Class), g.Name, p.Name, p.Name, p.Name))
			told++
		}
	}
	line := "Your application to " + g.Name + " is waiting for its officers. /applications lists yours."
	if told == 0 {
		line = "Your application to " + g.Name + " is waiting; none of its officers is on now. /applications lists yours."
	}
	SendClientMessage(sess, line)
	return nil
}

func (h *GuildHandler) finderUnapply(sess *session.Session, p *entity.Player, name string) error {
	if name == "" {
		SendErrorMessage(sess, "Usage: /unapply <guild>.")
		return nil
	}
	g := h.finderGuild(sess, name)
	if g == nil {
		return nil
	}
	had, err := h.finder.RemoveGuildApplication(g.ID, entity.GuildMemberID(p))
	if err != nil {
		return err
	}
	if !had {
		SendClientMessage(sess, "You have no application to "+g.Name+".")
		return nil
	}
	h.applicantsChanged()
	SendClientMessage(sess, "Your application to "+g.Name+" is taken back.")
	return nil
}

// officerGuild is p's guild when p may answer its applications, else an error
// line said and nil.
func (h *GuildHandler) officerGuild(sess *session.Session, p *entity.Player) *entity.Guild {
	g := h.gameWorld.GuildOf(p)
	if g == nil {
		SendErrorMessage(sess, "You are not in a guild.")
		return nil
	}
	if me, ok := h.gameWorld.GuildMemberRecord(g, entity.GuildMemberID(p)); !ok || me.Rank < entity.GuildOfficerRank {
		SendErrorMessage(sess, "Only officers and higher can do that.")
		return nil
	}
	return g
}

func (h *GuildHandler) finderApplications(sess *session.Session, p *entity.Player) error {
	now := time.Now()
	if h.gameWorld.GuildOf(p) == nil {
		mine, err := h.finder.CharacterApplications(entity.GuildMemberID(p))
		if err != nil {
			return err
		}
		if len(mine) == 0 {
			SendClientMessage(sess, "You have no applications waiting. /guilds lists the guilds.")
			return nil
		}
		SendClientMessage(sess, "Your applications (/unapply <guild> takes one back):")
		for _, a := range mine {
			if g := h.gameWorld.GuildByID(a.GuildID); g != nil {
				SendClientMessage(sess, "  "+g.Name+", "+agoLine(now.Sub(a.At)))
			}
		}
		return nil
	}
	g := h.officerGuild(sess, p)
	if g == nil {
		return nil
	}
	apps, err := h.finder.GuildApplications(g.ID)
	if err != nil {
		return err
	}
	if len(apps) == 0 {
		SendClientMessage(sess, "No one has applied to "+g.Name+".")
		return nil
	}
	SendClientMessage(sess, "Applications to "+g.Name+" (/gaccept <name> or /gdecline <name>):")
	for _, a := range apps {
		SendClientMessage(sess, fmt.Sprintf("  %s, level %d %s %s, %s", a.Name, a.Level, entity.RaceName(a.Race), entity.ClassName(a.Class), agoLine(now.Sub(a.At))))
	}
	return nil
}

func (h *GuildHandler) finderAnswer(sess *session.Session, p *entity.Player, name string, accept bool) error {
	g := h.officerGuild(sess, p)
	if g == nil {
		return nil
	}
	if name == "" {
		SendErrorMessage(sess, "Usage: /gaccept <name> or /gdecline <name>. /applications lists them.")
		return nil
	}
	apps, err := h.finder.GuildApplications(g.ID)
	if err != nil {
		return err
	}
	var app *database.GuildApplication
	for i := range apps {
		if strings.EqualFold(apps[i].Name, entity.PlainName(name)) {
			app = &apps[i]
		}
	}
	if app == nil {
		SendErrorMessage(sess, name+" has no application to "+g.Name+".")
		return nil
	}
	applicant := h.gameWorld.GuildMemberPlayer(app.PlayerID)
	if !accept {
		if _, err := h.finder.RemoveGuildApplication(g.ID, app.PlayerID); err != nil {
			return err
		}
		h.applicantsChanged()
		log.Printf("Guild: %s declines %s's application to %q", p.Name, app.Name, g.Name)
		SendClientMessage(sess, app.Name+"'s application is declined.")
		if applicant != nil {
			if as := h.gameWorld.FindSessionByEntityID(applicant.ServerID); as != nil {
				SendClientMessage(as, "Your application to "+g.Name+" was declined.")
			}
		}
		return nil
	}
	if applicant != nil {
		err = h.gameWorld.JoinGuild(g, applicant)
	} else {
		err = h.gameWorld.JoinGuildOffline(g, entity.GuildMember{ID: app.PlayerID, Name: app.Name, Class: app.Class, Race: app.Race, Level: app.Level})
	}
	switch {
	case err == entity.ErrInGuild:
		SendErrorMessage(sess, app.Name+" is in a guild already.")
	case err != nil:
		return err
	default:
		log.Printf("Guild: %s accepts %s into %q", p.Name, app.Name, g.Name)
		if applicant != nil {
			if as := h.gameWorld.FindSessionByEntityID(applicant.ServerID); as != nil {
				h.welcome(as, applicant, g, p.Name)
				SendClientMessage(as, "Your application to "+g.Name+" was accepted.")
			}
		} else if rec, ok := h.gameWorld.GuildMemberRecord(g, app.PlayerID); ok {
			h.broadcast(g, nil, entity.BuildGuildMember(rec, false), entity.BuildGuildAdded(p.Name, app.Name))
		}
		SendClientMessage(sess, app.Name+" is now a member of "+g.Name+".")
	}
	if err := h.finder.RemoveCharacterApplications(app.PlayerID); err != nil {
		return err
	}
	h.applicantsChanged()
	return nil
}

func (h *GuildHandler) finderAd(sess *session.Session, p *entity.Player, text string) error {
	g := h.officerGuild(sess, p)
	if g == nil {
		return nil
	}
	recruits, err := h.finder.GuildRecruits()
	if err != nil {
		return err
	}
	r := recruits[g.ID]
	switch strings.ToLower(text) {
	case "":
		msg, open := r.Message, "taking applications"
		if msg == "" {
			msg = "(no message)"
		}
		if r.Closed {
			open = "not taking applications"
		}
		SendClientMessage(sess, g.Name+" on the guild list, "+open+": "+shownTo(sess, msg))
		SendClientMessage(sess, "/guildad <text> sets the message; /guildad off takes the guild off the list, /guildad on puts it back.")
		return nil
	case "off":
		r.Closed = true
	case "on":
		r.Closed = false
	default:
		return h.finderMessage(sess, p, g, r, text)
	}
	return h.keepRecruit(sess, p, g, r)
}

// finderMessage sets g's recruiting message to text, as chat may be said: the
// guild takes applications again with one, and "" clears it.
func (h *GuildHandler) finderMessage(sess *session.Session, p *entity.Player, g *entity.Guild, r database.GuildRecruit, text string) error {
	text = strings.TrimSpace(chatLine(text, len(text)))
	if text != "" {
		if h.chatGate != nil && !h.chatGate(sess, p, "guild ad", text) {
			return nil
		}
		text = hateFilteredText(sess, p, "guild ad", text)
		if len(utf16.Encode([]rune(text))) > guildAdMaxUnits {
			SendErrorMessage(sess, fmt.Sprintf("Keep the message to %d characters.", guildAdMaxUnits))
			return nil
		}
		r.Closed = false
	}
	r.Message = text
	return h.keepRecruit(sess, p, g, r)
}

// keepRecruit keeps g's entry and says what it is now.
func (h *GuildHandler) keepRecruit(sess *session.Session, p *entity.Player, g *entity.Guild, r database.GuildRecruit) error {
	if err := h.finder.SetGuildRecruit(g.ID, r); err != nil {
		return err
	}
	log.Printf("Guild: %s set %q's guild list entry (closed %v): %q", p.Name, g.Name, r.Closed, r.Message)
	switch {
	case r.Closed:
		SendClientMessage(sess, g.Name+" is off the guild list and takes no applications.")
	case r.Message == "":
		SendClientMessage(sess, g.Name+" is on the guild list and takes applications.")
	default:
		SendClientMessage(sess, g.Name+" is on the guild list: "+shownTo(sess, r.Message))
	}
	return nil
}

// welcome gives a player who has just joined g its guild, and tells the
// members, as an accepted invitation does (by is who let it in).
func (h *GuildHandler) welcome(sess *session.Session, p *entity.Player, g *entity.Guild, by string) {
	h.sendFullGuild(sess, g)
	queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordJoined))
	h.gameWorld.MarkGuildAnnounced(p)
	if rec, ok := h.gameWorld.GuildMemberRecord(g, entity.GuildMemberID(p)); ok {
		h.broadcast(g, p, entity.BuildGuildMember(rec, true), entity.BuildGuildAdded(by, p.Name))
	}
}

// --- the window ---

// What a client's window asks (protocol.OpcodeGuildFinderData): its first byte.
const (
	finderAskList    = iota + 1
	finderAskApply   // a u32 guild
	finderAskUnapply // a u32 guild
	finderAskAccept  // a u32 applicant
	finderAskDecline // a u32 applicant
	finderAskMessage // the wide message
	finderAskOpen    // a u8, 1 takes applications
)

const (
	finderFirst, finderLast, finderShow = 1, 2, 4 // a part's flags
	finderInGuild, finderOfficer        = 1, 2    // the first part's standing
	finderGuildRow, finderApplicantRow  = 0, 1    // a row's kind
	finderApplied, finderClosed         = 1, 2    // a guild row's bits
	finderPartBytes                     = 1100    // one message, never cut in pieces (session.MaxFragmentSize)
)

// guildWindows is set on a server that keeps the list (SetFinder).
var guildWindows atomic.Bool

// SendGuildFinderOffer offers the session's client the list's window.
func SendGuildFinderOffer(sess *session.Session) {
	if guildWindows.Load() {
		queueReliable(sess, protocol.OpcodeGuildFinder, build(protocol.OpcodeGuildFinder, 6, func(w *buffer.Writer) { w.WriteUint32(1) }))
	}
}

// HandleFinderAnswer keeps the client's answer to the offer: a u32, nonzero
// for the window.
func (h *GuildHandler) HandleFinderAnswer(sess *session.Session, msg *protocol.Message) error {
	if data := msg.Data(); len(data) >= 4 {
		sess.SetGuildWindow(binary.LittleEndian.Uint32(data) != 0)
	}
	return nil
}

// HandleFinderAsk is the window's asks. Each but the list does what its command
// does, saying so in chat, and sends the list again.
func (h *GuildHandler) HandleFinderAsk(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 || h.finder == nil || h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	r := buffer.NewReader(data[1:])
	switch data[0] {
	case finderAskList:
	case finderAskApply, finderAskUnapply:
		id, err := r.ReadUint32()
		if err != nil {
			return nil
		}
		word := "apply"
		if data[0] == finderAskUnapply {
			word = "unapply"
		}
		if g := h.gameWorld.GuildByID(id); g != nil {
			h.FinderCommand(sess, p, word, g.Name)
		} else {
			SendErrorMessage(sess, "That guild is gone.")
		}
	case finderAskAccept, finderAskDecline:
		id, err := r.ReadUint32()
		if err != nil {
			return nil
		}
		g := h.officerGuild(sess, p)
		if g == nil {
			break
		}
		apps, err := h.finder.GuildApplications(g.ID)
		if err != nil {
			log.Printf("Guild: %v", err)
			return nil
		}
		word := "gaccept"
		if data[0] == finderAskDecline {
			word = "gdecline"
		}
		name := ""
		for _, a := range apps {
			if a.PlayerID == id {
				name = a.Name
			}
		}
		if name == "" {
			SendErrorMessage(sess, "That application is gone.")
			break
		}
		h.FinderCommand(sess, p, word, name)
	case finderAskMessage, finderAskOpen:
		g := h.officerGuild(sess, p)
		if g == nil {
			break
		}
		if data[0] == finderAskOpen {
			on, err := r.ReadByte()
			if err != nil {
				return nil
			}
			word := "off"
			if on != 0 {
				word = "on"
			}
			h.FinderCommand(sess, p, "guildad", word)
			break
		}
		text, ok := readWide(r)
		if !ok {
			return nil
		}
		recruits, err := h.finder.GuildRecruits()
		if err == nil {
			err = h.finderMessage(sess, p, g, recruits[g.ID], strings.TrimSpace(text))
		}
		if err != nil {
			log.Printf("Guild: %s's message: %v", p.Name, err)
			SendErrorMessage(sess, "That did not work; tell a GM.")
		}
	default:
		return nil
	}
	if err := h.sendFinder(sess, p, false); err != nil {
		log.Printf("Guild: %s's list: %v", p.Name, err)
	}
	return nil
}

// sendFinder sends p's window the list: the guilds taking applications, and to
// an officer its guild's applications. It opens the window when open.
func (h *GuildHandler) sendFinder(sess *session.Session, p *entity.Player, open bool) error {
	recruits, err := h.finder.GuildRecruits()
	if err != nil {
		return err
	}
	id := entity.GuildMemberID(p)
	mine, err := h.finder.CharacterApplications(id)
	if err != nil {
		return err
	}
	applied := map[uint32]bool{}
	for _, a := range mine {
		applied[a.GuildID] = true
	}
	var standing byte
	var own string
	var entry database.GuildRecruit
	var apps []database.GuildApplication
	if g := h.gameWorld.GuildOf(p); g != nil {
		standing, own, entry = finderInGuild, g.Name, recruits[g.ID]
		if me, ok := h.gameWorld.GuildMemberRecord(g, id); ok && me.Rank >= entity.GuildOfficerRank {
			standing |= finderOfficer
			if apps, err = h.finder.GuildApplications(g.ID); err != nil {
				return err
			}
		}
	}

	var rows [][]byte
	row := func(size int, f func(w *buffer.Writer)) {
		w := buffer.NewWriterSize(size)
		f(w)
		rows = append(rows, w.Buffer()[:w.Position()])
	}
	now := time.Now()
	for _, a := range apps {
		class, race := entity.ClassName(a.Class), entity.RaceName(a.Race)
		ago := agoLine(now.Sub(a.At))
		online := h.gameWorld.GuildMemberPlayer(a.PlayerID) != nil
		row(64+len(a.Name)+len(class)+len(race)+len(ago), func(w *buffer.Writer) {
			w.WriteByte(finderApplicantRow)
			w.WriteUint32(a.PlayerID)
			w.WriteStringUTF8(a.Name)
			w.Write7BitEncodedInt64(int64(a.Level))
			w.WriteStringUTF8(class)
			w.WriteStringUTF8(race)
			w.WriteByte(b2u8(online))
			w.WriteStringUTF8(ago)
		})
	}
	for _, g := range h.gameWorld.GuildSummaries() {
		r := recruits[g.ID]
		if r.Closed {
			continue
		}
		row(64+len(g.Name)+len(g.Leader)+len(r.Message), func(w *buffer.Writer) {
			w.WriteByte(finderGuildRow)
			w.WriteUint32(g.ID)
			w.WriteStringUTF8(g.Name)
			w.Write7BitEncodedInt64(int64(g.Members))
			w.Write7BitEncodedInt64(int64(g.Online))
			w.WriteStringUTF8(g.Leader)
			w.WriteStringUTF8(r.Message)
			var bits byte
			if applied[g.ID] {
				bits |= finderApplied
			}
			w.WriteByte(bits)
		})
	}

	flags := byte(finderFirst)
	if open {
		flags |= finderShow
	}
	for at := 0; ; {
		end, size := at, 0
		for end < len(rows) && (end == at || size+len(rows[end]) <= finderPartBytes) {
			size += len(rows[end])
			end++
		}
		if end == len(rows) {
			flags |= finderLast
		}
		sendFinderPart(sess, flags, standing, own, entry, rows[at:end], size)
		if end == len(rows) {
			return nil
		}
		at, flags = end, 0
	}
}

// sendFinderPart is OpcodeGuildFinderData from the server: a part of the list.
func sendFinderPart(sess *session.Session, flags, standing byte, own string, entry database.GuildRecruit, rows [][]byte, size int) {
	queueReliable(sess, protocol.OpcodeGuildFinderData, build(protocol.OpcodeGuildFinderData, size+64+len(own)+len(entry.Message), func(w *buffer.Writer) {
		w.WriteByte(1) // the version
		w.WriteByte(flags)
		if flags&finderFirst != 0 {
			w.WriteByte(standing)
			w.WriteStringUTF8(own)
			w.WriteStringUTF8(entry.Message)
			w.WriteByte(b2u8(entry.Closed))
		}
		w.Write7BitEncodedInt64(int64(len(rows)))
		for _, row := range rows {
			w.WriteBytes(row)
		}
	}))
}

// guildCount is n things: "1 member", "3 members".
func guildCount(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// agoLine says how long ago d was.
func agoLine(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "just now"
	case d < 48*time.Hour:
		return guildCount(int(d/time.Hour), "hour") + " ago"
	default:
		return guildCount(int(d/(24*time.Hour)), "day") + " ago"
	}
}
