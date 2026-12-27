package handlers

import (
	"log"
	"sync"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// guild.go — guild commands, the way a PS2 client sends them: one opcode,
// 0x0578, and a sub-command byte (the VIClientPart2EF24 senders, 0x00BEEC08 ..
// 0x00BEF600 [A]; claude-notes/go-client-egress-pass-20261016/senders.md §4):
//
//	1 create {wide name}       2 disband        3 leave
//	4 promote / 5 demote / 6 remove {zigzag member id}
//	8 invite {str8 name, wide guild name}       9 join {u32 inviter}
//	10 refuse {u32 inviter, u8 reason: 1 declined, 2 busy, 4 in a guild}
//	11 charter {wide text}     12 chat {wide text}
//
// A failure is 0x0579 {u8 command, u8 reason} (Recv0579 0x00BEF788 [A]):
// create 1 "group members in guilds" (565), 2 "name belongs to another
// guild" (566); otherwise 5 "not qualified" (546), 8 "not in a guild" (570),
// 11 "the guild is full" (584), 12 "Member is the lowest rank" (745). An
// invitation is 0x057A (Recv057A 0x00BEF6D8 [A]): 1 to the invitee
// {zigzag, u32 inviter id, str8 name, wide guild}, 2 to the inviter {zigzag,
// str8 name} "%s has accepted your invitation." (557), 3 to the inviter {u8
// code, str8 name}: 1 declined (558), 2 busy (559), 3 cannot accept (560),
// 4 already in a guild (576). The guild itself is 0x0468 (entity/guild.go).
// The invented 0x0469-0x046F, which no PS2 sends, are gone.

const opGuildCommand = protocol.GameOpcode(0x0578)

// The 0x0578 sub-commands.
const (
	guildCmdCreate  byte = 1
	guildCmdDisband byte = 2
	guildCmdLeave   byte = 3
	guildCmdPromote byte = 4
	guildCmdDemote  byte = 5
	guildCmdRemove  byte = 6
	guildCmdInvite  byte = 8
	guildCmdJoin    byte = 9
	guildCmdRefuse  byte = 10
	guildCmdCharter byte = 11
	guildCmdChat    byte = 12
	guildCmdShow    byte = 13 // Restore Guild (1) or Ignore Guild (0), entity/chathidden.go
)

// 0x0579 reasons.
const (
	guildFailGrouped    byte = 1  // create: 565
	guildFailName       byte = 2  // create: 566
	guildFailNotAllowed byte = 5  // 546
	guildFailNotInGuild byte = 8  // 570
	guildFailLowestRank byte = 12 // 745
	guildInviteDeclined byte = 1  // 0x057A/3: 558
	guildInviteBusy     byte = 2  // 559
	guildInviteCannot   byte = 3  // 560
	guildInviteInAGuild byte = 4  // 576

	guildOfficerRank     = entity.GuildOfficerRank // the lowest rank that may invite [P]
	guildCharterMaxUnits = 255
	guildNameMaxUnits    = 63
)

// GuildHandler handles the guild commands.
type GuildHandler struct {
	sessionManager *session.Manager
	gameWorld      *entity.World

	mu      sync.Mutex
	invites map[entity.EntityID]guildInvite // invitee → its waiting invitation

	// chatGate is a guild line's check (a GM's Silence and Snoop,
	// gmchannel.go): false keeps it from the guild.
	chatGate func(sess *session.Session, p *entity.Player, kind, text string) bool

	finder guildFinderStore // the guild list's messages and applications (guildfinder.go)

	portal   *Portal      // the name typed for a Summoning Portal (summonportal.go)
	mercs    *Mercs       // and for a saved team of mercenaries (mercteam.go)
	memories *MemoryBoard // and what the Board of Memories waits for (memoryboard.go)
}

type guildInvite struct {
	inviter entity.EntityID
	guild   uint32
	// sent is the id the invitation named its inviter by, what the answer sends
	// back though the invitee's view may since have moved the inviter
	// (answerInviter)
	sent uint32
}

// NewGuildHandler creates a guild handler.
func NewGuildHandler(sessionMgr *session.Manager) *GuildHandler {
	return &GuildHandler{sessionManager: sessionMgr, invites: make(map[entity.EntityID]guildInvite)}
}

// SetGameWorld sets the world and hooks departures: the guild sees a member
// go offline, and invitations to and from it lapse.
func (h *GuildHandler) SetGameWorld(gw *entity.World) {
	h.gameWorld = gw
	if gw != nil {
		gw.OnPlayerLeaving(h.playerLeaving)
	}
}

// RegisterHandlers registers 0x0578.
func (h *GuildHandler) RegisterHandlers(r *Registry) {
	r.Register(opGuildCommand, h.HandleGuildCommand)
	r.Register(protocol.OpcodeGuildFinder, h.HandleFinderAnswer)
	r.Register(protocol.OpcodeGuildFinderData, h.HandleFinderAsk)
}

// HandleGuildCommand is 0x0578.
func (h *GuildHandler) HandleGuildCommand(sess *session.Session, msg *protocol.Message) error {
	if h.gameWorld == nil {
		return nil
	}
	p := h.gameWorld.SessionPlayer(sess)
	if p == nil {
		return nil
	}
	r := newClientReader(msg)
	sub := r.u8()
	if r.err {
		return nil
	}
	switch sub {
	case guildCmdCreate:
		h.create(sess, p, consoleLine(r.str16(guildNameMaxUnits), guildNameMaxUnits))
	case guildCmdDisband:
		h.disband(sess, p)
	case guildCmdLeave:
		h.leave(sess, p)
	case guildCmdPromote, guildCmdDemote:
		delta := 1
		if sub == guildCmdDemote {
			delta = -1
		}
		h.rank(sess, p, sub, uint32(r.signed()), delta)
	case guildCmdRemove:
		h.remove(sess, p, uint32(r.signed()))
	case guildCmdInvite:
		name := r.str8(24)
		r.str16(64) // the guild's name, as the inviter's client has it
		h.invite(sess, p, name)
	case guildCmdJoin:
		h.join(sess, p, r.u32())
	case guildCmdRefuse:
		inviter := r.u32()
		h.refuse(sess, p, inviter, r.u8())
	case guildCmdCharter:
		h.charter(sess, p, writtenBlock(r.str16(guildCharterMaxUnits), guildCharterMaxUnits))
	case guildCmdChat:
		text := r.str16(1023)
		if r.err {
			return nil
		}
		h.chatLine(sess, p, plainText(text))
	case guildCmdShow:
		show := r.u8() != 0
		if r.err || !h.gameWorld.SetGuildChatShown(sess, show) {
			return nil
		}
		word := entity.GuildWordHidden
		if show {
			word = entity.GuildWordShown
		}
		log.Printf("Guild: %s has its guild's chat shown: %v", p.Name, show)
		h.sendTo(p, entity.BuildGuildWord(word))
	default:
		log.Printf("Guild: sub-command %d from %s ignored", sub, p.Name)
	}
	return nil
}

// chatLine is the guild's chat, 0x0578 sub 12's or OpcodeItemLinkSay's route 2
// with its links (itemlinks.go): the line cleaned as every relayed line is. A
// typed line in guild mode comes here, a portal's name too (summonportal.go),
// which takes the text alone. Recv0468/5 prints the line alone, so the speaker
// goes into it; every online member hears it, the speaker too, a client that
// takes links with them (relayTo).
func (h *GuildHandler) chatLine(sess *session.Session, p *entity.Player, line chatText) {
	if line = line.clean(chatLineMost); line.text == "" {
		return
	}
	// Prompts for a name still accept only the console alphabet. The Board of
	// Memories may wait for a letter, and holds a name to its own letters itself.
	answer := consoleLine(line.text, chatLineMost)
	if h.portal.TakeName(sess, p, answer) || h.mercs.TakeTeamName(sess, p, answer) ||
		h.memories.TakeLine(sess, p, line.text) {
		return
	}
	g := h.gameWorld.GuildOf(p)
	if g == nil {
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdChat, guildFailNotInGuild))
		return
	}
	if h.chatGate != nil && !h.chatGate(sess, p, "guild", line.text) {
		return
	}
	line = hateFiltered(sess, p, "guild", line) // chatfilter.go: the guild window's line
	line = line.wrap(p.Name+": ", "").made()
	payload := entity.BuildGuildChat(0, line.text)
	hear := h.gameWorld.GuildChatHearers(g.ID, p) // not who chose Ignore Guild (entity/chathidden.go)
	if len(line.links) == 0 && line.ps2 == "" {
		for _, m := range hear {
			h.sendTo(m, payload)
		}
		return
	}
	var fallback []byte
	if line.ps2 != "" {
		fallback = entity.BuildGuildChat(0, line.ps2)
	}
	for _, m := range hear {
		if s := h.gameWorld.FindSessionByEntityID(m.ServerID); s != nil {
			shown := line.forSession(s)
			data := payload
			if shown != line.text {
				data = fallback
			}
			relayTo(s, protocol.OpcodeGuildInfo, data, line, shown, guildLineMost)
		}
	}
}

func (h *GuildHandler) create(sess *session.Session, p *entity.Player, name string) {
	// a guild's name is held to the name filter (the GM Jibrish, 2026-12-09:
	// "also blocks names, mercenary names, guilds"); a GM's #makeguild is not
	if RefusedLabel(name) {
		log.Printf("Guild: %s's guild name %q refused by the name filter", p.Name, name)
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdCreate, guildFailName))
		return
	}
	g, err := h.gameWorld.CreateGuild(name, p)
	switch err {
	case nil:
	case entity.ErrInGuild:
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdCreate, guildFailGrouped))
		return
	default:
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdCreate, guildFailName))
		return
	}
	log.Printf("Guild: %s created %q (%d)", p.Name, g.Name, g.ID)
	founders := h.foundWithGroup(p, g)
	h.sendFullGuild(sess, g)
	queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordJoined))
	h.gameWorld.MarkGuildAnnounced(p)
	for _, m := range founders {
		if ms := h.gameWorld.FindSessionByEntityID(m.ServerID); ms != nil {
			h.sendFullGuild(ms, g)
			queueReliable(ms, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordCreated))
			h.gameWorld.MarkGuildAnnounced(m)
		}
	}
}

// foundWithGroup puts the group p leads into its new guild g, and is those who
// joined (Heirloom petition 4785): a guild is its founding group's, the disc's
// own words (word 567 "You must be the leader of a full group to create a guild",
// and 577, to the others, "The group leader has created a guild"). One in a guild
// already stays in it; a raid's members are asked one by one.
func (h *GuildHandler) foundWithGroup(p *entity.Player, g *entity.Guild) []*entity.Player {
	group := h.gameWorld.GroupMembers(p)
	if len(group) == 0 || group[0] != p || h.gameWorld.GroupIsRaid(p) {
		return nil
	}
	var joined []*entity.Player
	for _, m := range group[1:] {
		if h.gameWorld.JoinGuild(g, m) == nil {
			log.Printf("Guild: %s joined %q with its founder's group", m.Name, g.Name)
			joined = append(joined, m)
		}
	}
	return joined
}

func (h *GuildHandler) disband(sess *session.Session, p *entity.Player) {
	g, online, err := h.gameWorld.DisbandGuild(p)
	if h.failed(sess, guildCmdDisband, err) {
		return
	}
	log.Printf("Guild: %s disbanded %q", p.Name, g.Name)
	for _, m := range online {
		h.sendTo(m, entity.BuildGuildWord(entity.GuildWordDisbanded), entity.BuildGuildReset())
	}
}

func (h *GuildHandler) leave(sess *session.Session, p *entity.Player) {
	id := entity.GuildMemberID(p)
	g, ended, lead, err := h.gameWorld.LeaveGuild(p)
	if h.failed(sess, guildCmdLeave, err) {
		return
	}
	log.Printf("Guild: %s left %q", p.Name, g.Name)
	queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildReset())
	if ended {
		return
	}
	h.broadcast(g, nil, entity.BuildGuildRemoveMember(id))
	h.announceLead(g, lead)
}

func (h *GuildHandler) rank(sess *session.Session, p *entity.Player, sub byte, id uint32, delta int) {
	g, m, err := h.gameWorld.SetGuildRank(p, id, delta)
	if err == entity.ErrLowestRank {
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(sub, guildFailLowestRank))
		return
	}
	if h.failed(sess, sub, err) {
		return
	}
	log.Printf("Guild: %s set %s to rank %d", p.Name, m.Name, m.Rank)
	h.broadcast(g, nil, entity.BuildGuildMember(*m, h.gameWorld.GuildMemberPlayer(m.ID) != nil))
	if t := h.gameWorld.GuildMemberPlayer(m.ID); t != nil {
		h.sendTo(t, entity.BuildGuildWord(entity.GuildWordRank))
	}
}

func (h *GuildHandler) remove(sess *session.Session, p *entity.Player, id uint32) {
	removed := h.gameWorld.GuildMemberPlayer(id)
	g, m, err := h.gameWorld.RemoveGuildMember(p, id)
	if h.failed(sess, guildCmdRemove, err) {
		return
	}
	log.Printf("Guild: %s removed %s from %q", p.Name, m.Name, g.Name)
	if removed != nil {
		h.sendTo(removed, entity.BuildGuildWord(entity.GuildWordRemoved), entity.BuildGuildReset())
	}
	h.broadcast(g, removed, entity.BuildGuildRemoveMember(id))
}

func (h *GuildHandler) invite(sess *session.Session, p *entity.Player, name string) {
	g := h.gameWorld.GuildOf(p)
	if g == nil {
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdInvite, guildFailNotInGuild))
		return
	}
	if me, ok := h.gameWorld.GuildMemberRecord(g, entity.GuildMemberID(p)); !ok || me.Rank < guildOfficerRank {
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(guildCmdInvite, guildFailNotAllowed))
		return
	}
	invitee := h.gameWorld.PlayerByName(name)
	switch {
	case invitee == nil || invitee == p:
		queueReliable(sess, protocol.OpcodeGuildInviteStuff, buildGuildInviteResult(guildInviteCannot, name))
		return
	case invitee.GuildID != 0:
		queueReliable(sess, protocol.OpcodeGuildInviteStuff, buildGuildInviteResult(guildInviteInAGuild, invitee.Name))
		return
	}
	// the inviter's id as the invitee's client knows it (ids are per session);
	// what 9 or 10 sends back resolves through that same table, or is that id
	is := h.gameWorld.FindSessionByEntityID(invitee.ServerID)
	inv := guildInvite{inviter: p.ServerID, guild: g.ID}
	if is != nil {
		inv.sent = h.gameWorld.IDSeenBy(is, p)
	}
	h.mu.Lock()
	h.invites[invitee.ServerID] = inv
	h.mu.Unlock()
	log.Printf("Guild: %s invites %s to %q", p.Name, invitee.Name, g.Name)
	if is != nil {
		queueReliable(is, protocol.OpcodeGuildInviteStuff, buildGuildInvitation(inv.sent, p.Name, g.Name))
	}
}

// answerInviter is whom an answer naming inviterID to invitation inv answers:
// the player the id names now, else, when the id is the one the invitation was
// sent with, its inviter (the invitee's view moved it meanwhile), or nil.
func (h *GuildHandler) answerInviter(sess *session.Session, inv guildInvite, inviterID uint32) *entity.Player {
	if inviter := h.gameWorld.PlayerSeenBy(sess, inviterID); inviter != nil && inviter.ServerID == inv.inviter {
		return inviter
	}
	if inv.sent != 0 && inviterID == inv.sent {
		return h.gameWorld.PlayerByEntity(inv.inviter)
	}
	return nil
}

func (h *GuildHandler) join(sess *session.Session, p *entity.Player, inviterID uint32) {
	inv, ok := h.takeInvite(p.ServerID)
	if !ok {
		log.Printf("Guild: %s's yes to %#x: no invitation", p.Name, inviterID)
		return
	}
	inviter := h.answerInviter(sess, inv, inviterID)
	if inviter == nil {
		log.Printf("Guild: %s's yes to %#x: its inviter is gone", p.Name, inviterID)
		return
	}
	g := h.gameWorld.GuildByID(inv.guild)
	if g == nil || h.gameWorld.JoinGuild(g, p) != nil {
		return
	}
	log.Printf("Guild: %s joined %q", p.Name, g.Name)
	h.welcome(sess, p, g, inviter.Name)
	if h.finder != nil { // its applications are answered
		if err := h.finder.RemoveCharacterApplications(entity.GuildMemberID(p)); err != nil {
			log.Printf("Guild: %v", err)
		}
		h.applicantsChanged()
	}
	h.sendRaw(inviter, protocol.OpcodeGuildInviteStuff, buildGuildInviteAccepted(p.Name))
}

func (h *GuildHandler) refuse(sess *session.Session, p *entity.Player, inviterID uint32, reason byte) {
	inv, ok := h.takeInvite(p.ServerID)
	if !ok {
		return
	}
	inviter := h.answerInviter(sess, inv, inviterID)
	if inviter == nil {
		return
	}
	code := guildInviteDeclined
	why := "declined"
	switch reason {
	case 2:
		// its client's own word: a window or the chat line was open (CLIENT's
		// IsLootable, the game in mode 0, as vanilla's guild.rs has it)
		code, why = guildInviteBusy, "busy (a window or the chat line open)"
	case 4:
		code, why = guildInviteInAGuild, "in a guild"
	}
	log.Printf("Guild: %s refuses %s's invitation: %s", p.Name, inviter.Name, why)
	h.sendRaw(inviter, protocol.OpcodeGuildInviteStuff, buildGuildInviteResult(code, p.Name))
}

func (h *GuildHandler) charter(sess *session.Session, p *entity.Player, text string) {
	text = hateFilteredText(sess, p, "charter", text) // chatfilter.go: every member reads it
	g, err := h.gameWorld.SetCharter(p, text)
	if h.failed(sess, guildCmdCharter, err) {
		return
	}
	log.Printf("Guild: %s set %q's charter", p.Name, g.Name)
	for _, m := range h.gameWorld.GuildMembers(g.ID) {
		if s := h.gameWorld.FindSessionByEntityID(m.ServerID); s != nil {
			queueReliable(s, protocol.OpcodeGuildInfo, entity.BuildGuildInfoFor(s, g))
			queueReliable(s, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordCharter))
		}
	}
}

// failed answers a command's error with 0x0579 and reports whether there
// was one.
func (h *GuildHandler) failed(sess *session.Session, cmd byte, err error) bool {
	switch err {
	case nil:
		return false
	case entity.ErrNotInGuild:
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(cmd, guildFailNotInGuild))
	default:
		queueReliable(sess, protocol.OpcodeGuildCommandFailed, buildGuildFailed(cmd, guildFailNotAllowed))
	}
	return true
}

// announceLead tells the guild who leads it now, when that changed.
func (h *GuildHandler) announceLead(g *entity.Guild, lead *entity.GuildMember) {
	if lead == nil {
		return
	}
	t := h.gameWorld.GuildMemberPlayer(lead.ID)
	h.broadcast(g, nil, entity.BuildGuildMember(*lead, t != nil))
	if t != nil {
		h.sendTo(t, entity.BuildGuildWord(entity.GuildWordRank))
	}
}

// playerLeaving: the guild sees the member go offline; its invitations lapse.
func (h *GuildHandler) playerLeaving(p *entity.Player) {
	h.mu.Lock()
	delete(h.invites, p.ServerID)
	for invitee, inv := range h.invites {
		if inv.inviter == p.ServerID {
			delete(h.invites, invitee)
		}
	}
	h.mu.Unlock()
	g := h.gameWorld.GuildOf(p)
	if g == nil {
		return
	}
	if rec, ok := h.gameWorld.GuildMemberRecord(g, entity.GuildMemberID(p)); ok {
		h.broadcast(g, p, entity.BuildGuildMember(rec, false))
	}
}

func (h *GuildHandler) takeInvite(invitee entity.EntityID) (guildInvite, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	inv, ok := h.invites[invitee]
	delete(h.invites, invitee)
	return inv, ok
}

// sendFullGuild sends 0x0468/1 and a 0x0468/3 per member, as the reference server's
// world entry does.
func (h *GuildHandler) sendFullGuild(sess *session.Session, g *entity.Guild) {
	queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildInfoFor(sess, g))
	for _, r := range h.gameWorld.GuildRoster(g) {
		queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildMember(r.GuildMember, r.Online))
	}
}

// broadcast sends 0x0468 messages to g's online members but skip.
func (h *GuildHandler) broadcast(g *entity.Guild, skip *entity.Player, msgs ...[]byte) {
	for _, m := range h.gameWorld.GuildMembers(g.ID) {
		if m != skip {
			h.sendTo(m, msgs...)
		}
	}
}

// sendTo queues 0x0468 messages to p.
func (h *GuildHandler) sendTo(p *entity.Player, msgs ...[]byte) {
	for _, m := range msgs {
		h.sendRaw(p, protocol.OpcodeGuildInfo, m)
	}
}

func (h *GuildHandler) sendRaw(p *entity.Player, op protocol.GameOpcode, payload []byte) {
	if sess := h.gameWorld.FindSessionByEntityID(p.ServerID); sess != nil {
		queueReliable(sess, op, payload)
	}
}

// buildGuildFailed is 0x0579: the command and why it failed.
func buildGuildFailed(cmd, reason byte) []byte {
	return build(protocol.OpcodeGuildCommandFailed, 4, func(w *buffer.Writer) {
		w.WriteByte(cmd)
		w.WriteByte(reason)
	})
}

// buildGuildInvitation is 0x057A/1, to the invitee: a zigzag Recv057A reads
// past (0), the inviter's id (what 9 and 10 send back), its name and the
// guild's.
func buildGuildInvitation(inviterID uint32, inviter, guild string) []byte {
	return build(protocol.OpcodeGuildInviteStuff, 256, func(w *buffer.Writer) {
		w.WriteByte(1)
		w.Write7BitEncodedInt64(0)
		w.WriteUint32(inviterID)
		writeString8(w, inviter, 24)
		writeWideString(w, guild, 128)
	})
}

// buildGuildInviteAccepted is 0x057A/2, to the inviter: "%s has accepted
// your invitation." (557).
func buildGuildInviteAccepted(name string) []byte {
	return build(protocol.OpcodeGuildInviteStuff, 64, func(w *buffer.Writer) {
		w.WriteByte(2)
		w.Write7BitEncodedInt64(0)
		writeString8(w, name, 24)
	})
}

// buildGuildInviteResult is 0x057A/3, to the inviter: why an invitation
// went nowhere.
func buildGuildInviteResult(code byte, name string) []byte {
	return build(protocol.OpcodeGuildInviteStuff, 64, func(w *buffer.Writer) {
		w.WriteByte(3)
		w.WriteByte(code)
		writeString8(w, name, 24)
	})
}

// guildFallHandover is a Hardcore fall's guild: when the fallen was its
// guild's master, the lead passes to the highest member still playing
// (entity/guildfall.go, petition 2384) and the guild's members online are
// shown both new ranks, as a leave's lead is (announceLead); the new master
// is told its rank changed.
func guildFallHandover(w *entity.World, id uint32) {
	if w == nil {
		return
	}
	c, ok := w.GuildFall(id)
	if !ok {
		return
	}
	lead := w.GuildMemberPlayer(c.NewLead.ID)
	msgs := [][]byte{
		entity.BuildGuildMember(c.Fallen, w.GuildMemberPlayer(c.Fallen.ID) != nil),
		entity.BuildGuildMember(c.NewLead, lead != nil),
	}
	for _, m := range w.GuildMembers(c.Guild.ID) {
		if sess := w.FindSessionByEntityID(m.ServerID); sess != nil {
			for _, msg := range msgs {
				queueReliable(sess, protocol.OpcodeGuildInfo, msg)
			}
		}
	}
	if lead != nil {
		if sess := w.FindSessionByEntityID(lead.ServerID); sess != nil {
			queueReliable(sess, protocol.OpcodeGuildInfo, entity.BuildGuildWord(entity.GuildWordRank))
		}
	}
}
