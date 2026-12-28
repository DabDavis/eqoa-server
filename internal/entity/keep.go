package entity

// keep.go — what a restart of the server process carries of the World for
// each session it keeps (claude-notes/session-keep-restart-20261106.md;
// session/keep.go has the connection's half, network/udp/keep.go the rest).
//
// A character comes back through its row, as at a login: the shutdown's save
// (SaveAll) writes its place, level, effects, standings, masteries, a rez's
// share and its hit points first. What a login does not carry is kept here:
// the id its client knows its target by, its lockouts, what its client asked
// for (power bars, the duel window), whether it was dead, and, per session,
// which entity sits on each of the client's entity slots under which id: the
// client keeps its scene through the restart, and each slot must go on
// describing the entity it shows (an NPC's id is its row's, a player's its
// character's, the same in the new process), or take it away. Groups are
// formed again among the characters that came back. A fight, a cast on its
// way, a duel, a trade and an invitation end. A pet comes through with its
// owner (KeptPet, keeppet.go: petition 1363). The creatures come through by
// keepnpc.go.

import (
	"fmt"
	"slices"
	"time"

	"github.com/eqoa/server/internal/session"
)

// KeptPlayer is what a restart carries of a player beyond its row.
type KeptPlayer struct {
	CharServerID uint32        `json:"char"`
	Name         string        `json:"name"`
	Dead         bool          `json:"dead,omitempty"`
	Target       uint32        `json:"target,omitempty"`
	Lockouts     []KeptLockout `json:"lockouts,omitempty"`
	PowerBars    bool          `json:"power_bars,omitempty"`
	PetEffects   bool          `json:"pet_effects,omitempty"`
	GroupEffects bool          `json:"group_effects,omitempty"`
	// GroupEffectsV2: its client asked for version 2, names and times (groupeffects.go)
	GroupEffectsV2 bool `json:"group_effects_v2,omitempty"`
	BuffWindow     bool `json:"buff_window,omitempty"`
	RaidRoster     bool `json:"raid_roster,omitempty"`
	// RaidRosterGroups: its roster carries group numbers (raidsubgroups.go)
	RaidRosterGroups bool `json:"raid_roster_groups,omitempty"`
	// RaidRosterKinds: its roster carries each record's kind (raidroster.go)
	RaidRosterKinds bool       `json:"raid_roster_kinds,omitempty"`
	RaidWindows     bool       `json:"raid_windows,omitempty"`
	DuelWindow      bool       `json:"duel_window,omitempty"`
	GM              bool       `json:"gm,omitempty"`
	HideGMTag       bool       `json:"hide_gm_tag,omitempty"`
	SubGM           bool       `json:"sub_gm,omitempty"` // a sub GM's [Test] tag (testtag.go)
	Flying          bool       `json:"flying,omitempty"`
	Noclip          bool       `json:"noclip,omitempty"` // a GM's /noclip (noclip.go)
	Place           [3]float32 `json:"place"`
	World           uint8      `json:"world"`
	RaceLabels      bool       `json:"race_labels,omitempty"`
	// ClassLabels: the session's client asked for the class labels (classlabels.go)
	ClassLabels bool `json:"class_labels,omitempty"`
	// WeatherDraws: its client draws the weather's timelines (weather.go,
	// 0x7E93): without it a resumed vanilla was sent no 0x7E94 again
	WeatherDraws bool `json:"weather_draws,omitempty"`
	// RecordWindow: its client has the combat record window (combatrecord.go)
	RecordWindow bool `json:"record_window,omitempty"`
	// PvP: its flag (pvp.go), and how long it must yet stay on
	PvP       bool  `json:"pvp,omitempty"`
	PvPHoldMS int64 `json:"pvp_hold_ms,omitempty"`
	// AFK: its away tag (afk.go), its message and the place it went away
	// from; the tellers' minute is not kept (one may be answered once more)
	AFK      bool        `json:"afk,omitempty"`
	AFKMsg   string      `json:"afk_msg,omitempty"`
	AFKPlace *[3]float32 `json:"afk_place,omitempty"`
	// Jumps: its client jumps (jump.go)
	Jumps bool `json:"jumps,omitempty"`
	// DPSMeter: its client draws a damage meter (dpsmeter.go); its fight ends
	// at the restart
	DPSMeter bool `json:"dps_meter,omitempty"`
	// DPSMeterLayout: the layout it asked for (0 read as 1: a keep file of
	// before layout 2)
	DPSMeterLayout uint8 `json:"dps_meter_layout,omitempty"`
	// FactionTrack: the words naming the faction its client follows on the
	// HUD (factiontrack.go), sent again at the resume
	FactionTrack string `json:"faction_track,omitempty"`
	// StatFigures: its client's stat window was open, sent the offence and
	// defence figures (statfigures.go)
	StatFigures bool `json:"stat_figures,omitempty"`
	// ProfanityOff: the player turned the profanity filter off (0x0045,
	// /filter, or its client's setting: handlers/profanity.go)
	ProfanityOff bool `json:"profanity_off,omitempty"`
	// ProfanityMedium: its client's setting was Medium (only slurs masked)
	ProfanityMedium bool `json:"profanity_medium,omitempty"`
	// LFG: registered in the group search (lfg.go; petition 1582: a
	// restart dropped every registration), and the group's chat hidden
	LFG bool `json:"lfg,omitempty"`
	// AutoGroup: when it joined the auto-group queue, Unix ms (autogroup.go), 0 out of it
	AutoGroup       int64 `json:"auto_group,omitempty"`
	GroupChatHidden bool  `json:"group_chat_hidden,omitempty"`
	// GuildChatHidden, ShoutsHidden: the quick chat's Ignore Guild and Ignore
	// Shouts (chathidden.go)
	GuildChatHidden bool `json:"guild_chat_hidden,omitempty"`
	ShoutsHidden    bool `json:"shouts_hidden,omitempty"`
	// Listing: its group's listing in the group finder (groupfinder.go), nil none;
	// who was asking to join asks again
	Listing *GroupListing `json:"listing,omitempty"`
	// Listed: when it was listed, Unix ms: the first listed fill first
	Listed int64 `json:"listed,omitempty"`
	// FinderJoined: when the group finder put it in its group, Unix ns, 0 it did not
	FinderJoined int64 `json:"finder_joined,omitempty"`
	// Looking: on the group finder's looking for group list (groupfinderlook.go)
	Looking *FinderLook `json:"looking,omitempty"`
	// Pet: its pet, summoned or charmed (keeppet.go), nil none
	Pet *KeptPet `json:"pet,omitempty"`
	// SidePet: the animal a stacking charm keeps beside it (stackcharm.go),
	// nil none
	SidePet *KeptPet `json:"side_pet,omitempty"`
	// Mercs and Familiar: its mercenaries, out and on standby, and its
	// familiar (keepmerc.go), none for none. Merc is a process's before
	// 2026-11-12 (one merc a player): its slot 1, read, never written
	Mercs    []KeptMerc    `json:"mercs,omitempty"`
	Merc     *KeptMerc     `json:"merc,omitempty"`
	Familiar *KeptFamiliar `json:"familiar,omitempty"`
	// Totems are its totems standing (totem.go), oldest first
	Totems []KeptTotem `json:"totems,omitempty"`
	// GMModes: its GM modes, Safe Mode and the rest (keepgm.go), nil none
	GMModes *KeptGMModes `json:"gm_modes,omitempty"`
	// NPCDebuffs: its client draws its effects on creatures under their plates (npcdebuffs.go)
	NPCDebuffs bool `json:"npc_debuffs,omitempty"`
	// NPCOverhead: its client draws icons over creatures' heads (npcoverhead.go)
	NPCOverhead bool `json:"npc_overhead,omitempty"`
}

// KeptLockout is a spell's lockout and what is left of it.
type KeptLockout struct {
	Spell  int   `json:"spell"`
	Index  int   `json:"index"`
	LeftMS int64 `json:"left_ms"`
}

// KeptView is a session's entity slots past the player's own (index i is slot
// i+1), and the next id it numbers an entity with.
type KeptView struct {
	Slots []KeptSlot `json:"slots"`
	Next  uint32     `json:"next"`
}

// KeptSlot is an entity on a slot: an NPC by its row's id, a player by its
// character's (its entity id may be another, CreatePlayer), with its name to
// tell the same one; and the id the client knows it by.
type KeptSlot struct {
	Kind   string `json:"kind,omitempty"` // "npc", "player", "plate" (a board's name plate: boardplate.go), "boardtitle" (its title over it), "ghost" (ghost.go: let go of at a restart, and shown anew), "" empty
	ID     uint32 `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Object uint32 `json:"object,omitempty"`
}

// KeptGroup is a group by its members' characters, the leader first.
type KeptGroup struct {
	ID      uint32   `json:"id"`
	Members []uint32 `json:"members"`
	// a raid's own (raidrules.go): its flag, its loot rule, its helper and main
	// assist by their characters
	Flagged      bool     `json:"flagged,omitempty"`
	Loot         LootRule `json:"loot,omitempty"`
	LootSelected bool     `json:"loot_selected,omitempty"`
	Helper       uint32   `json:"helper,omitempty"`
	Assist       uint32   `json:"assist,omitempty"`
	// Subs: each member's group inside the raid, by Members' places
	// (raidsubgroups.go); none from a server before them: filled again
	Subs []uint8 `json:"subs,omitempty"`
	// Order is every member in its place, players and mercs (mercgroup.go):
	// a merc by its owner's character and its slot. A group of a player and
	// its mercs alone is kept by it (Members one player), under its own id.
	// Before 2026-11-16 a merc was put back at the group upkeep after the
	// players, in no kept order, and the group of an owner and its mercs alone
	// was formed anew under another id (petition 2213). A snapshot without it
	// is formed from Members, its mercs coming at the upkeep.
	Order []KeptGroupMember `json:"order,omitempty"`
}

// KeptGroupMember is one place in a kept group: a player (Merc 0) or the
// player's merc of slot Merc.
type KeptGroupMember struct {
	Char uint32 `json:"char"`
	Merc int    `json:"merc,omitempty"`
}

// KeepPlayer is what a restart carries of sess's player, false when it has
// none.
func (w *World) KeepPlayer(sess *session.Session, now time.Time) (KeptPlayer, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return KeptPlayer{}, false
	}
	k := KeptPlayer{CharServerID: p.CharServerID, Name: p.Name, Dead: p.IsDead() || p.respawnPending(),
		Target: p.TargetObjectID, PowerBars: p.PowerBars, RaidRoster: p.RaidRoster, RaidRosterGroups: p.RaidRosterGroups, RaidRosterKinds: p.RaidRosterKinds, RaidWindows: p.RaidWindows, DuelWindow: p.DuelWindow, GM: p.GM, HideGMTag: p.HideGMTag, SubGM: p.SubGM, Flying: p.Flying, Noclip: p.Noclip,
		Place: [3]float32{p.X, p.Y, p.Z}, World: p.World, PetEffects: p.PetEffects}
	k.BuffWindow = p.BuffWindow
	k.StatFigures = p.StatFigures
	k.GroupEffects, k.GroupEffectsV2 = p.GroupEffects, p.GroupEffectsV2
	k.NPCDebuffs = p.NPCDebuffs
	k.NPCOverhead = p.NPCOverhead
	k.RaceLabels = p.RaceLabels
	k.ClassLabels = sess.ClassLabels()
	k.WeatherDraws = p.WeatherDraws
	k.RecordWindow = p.RecordWindow
	k.Jumps = p.Jumps
	if p.factionTrack != nil {
		k.FactionTrack = p.factionTrack.asked
	}
	k.DPSMeter = p.dps != nil
	if p.dps != nil {
		k.DPSMeterLayout = p.dps.layout
	}
	k.ProfanityOff, k.ProfanityMedium = p.ProfanityFilterOff, p.ProfanityFilterMedium
	k.LFG, k.GroupChatHidden = p.LFG, p.GroupChatHidden
	k.GuildChatHidden, k.ShoutsHidden = p.GuildChatHidden, p.ShoutsHidden
	if !p.finderJoined.IsZero() {
		k.FinderJoined = p.finderJoined.UnixNano()
	}
	if l := w.listings[p.ServerID]; l != nil {
		listing := l.GroupListing
		k.Listing, k.Listed = &listing, l.since.UnixMilli()
	}
	if l := w.looking[p.ServerID]; l != nil {
		look := *l
		k.Looking = &look
	}
	if !p.autoSince.IsZero() {
		k.AutoGroup = p.autoSince.UnixMilli()
	}
	if p.pvp.on {
		k.PvP, k.PvPHoldMS = true, max(0, p.pvp.hold.Sub(now).Milliseconds())
	}
	if p.afk.on {
		at := p.afk.at
		k.AFK, k.AFKMsg, k.AFKPlace = true, p.afk.msg, &at
	}
	for _, l := range p.Lockouts {
		if left := l.until.Sub(now); left > 0 {
			k.Lockouts = append(k.Lockouts, KeptLockout{Spell: l.spellID, Index: l.displayIndex, LeftMS: left.Milliseconds()})
		}
	}
	k.Pet = w.keptPetLocked(p, now)         // keeppet.go
	k.SidePet = w.keptSidePetLocked(p, now) // stackcharm.go
	k.Mercs = w.keptMercsLocked(p, now)     // keepmerc.go
	k.Familiar = w.keptFamiliarLocked(p)
	k.Totems = w.keptTotemsLocked(p, now)
	w.ctfKeptAwayLocked(p, &k) // what waits outside the arena, carried as if out (ctfaway.go)
	k.GMModes = w.keptGMModesLocked(p)
	return k, true
}

// RestoreKeptPlayer gives sess's player, built anew from its row, what its
// last process kept of it: its target, its lockouts (their time running on
// from now) and what its client asked for. It reports whether sess has a
// player.
func (w *World) RestoreKeptPlayer(sess *session.Session, k KeptPlayer, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.sessionPlayerLocked(sess)
	if p == nil {
		return false
	}
	p.TargetObjectID = k.Target
	p.Lockouts = p.Lockouts[:0]
	for _, l := range k.Lockouts {
		p.Lockouts = append(p.Lockouts, castLockout{spellID: l.Spell, displayIndex: l.Index,
			until: now.Add(time.Duration(l.LeftMS) * time.Millisecond)})
	}
	p.RaceLabels, p.raceLabelsSent = k.RaceLabels, "" // the client keeps its list; a data step may have changed it
	p.PowerBars, p.powerBarsSent, p.powerBarsDue = k.PowerBars, "", k.PowerBars
	// the weather in full again, the byte at once (0x00C7) and the timelines
	// (0x7E94): its client's last may be from before a GM's weather came back
	p.WeatherDraws, p.weatherSent, p.weatherKey = k.WeatherDraws, false, ""
	p.ProfanityFilterOff, p.ProfanityFilterMedium = k.ProfanityOff, k.ProfanityMedium
	p.LFG, p.GroupChatHidden = k.LFG, k.GroupChatHidden
	p.GuildChatHidden, p.ShoutsHidden = k.GuildChatHidden, k.ShoutsHidden
	if k.FinderJoined != 0 {
		p.finderJoined = time.Unix(0, k.FinderJoined)
	}
	if k.Listing != nil {
		w.listLocked(p, *k.Listing)
		if k.Listed != 0 {
			w.listings[p.ServerID].since = time.UnixMilli(k.Listed)
		}
	}
	if k.Looking != nil {
		w.lookLocked(p, *k.Looking)
	}
	if k.AutoGroup != 0 {
		p.autoSince = time.UnixMilli(k.AutoGroup)
	}
	p.PetEffects, p.petEffectsSent, p.petEffectsDue = k.PetEffects, "", k.PetEffects // its pet's set again once the pet is back
	p.BuffWindow, p.buffWindowSent, p.buffWindowDue = k.BuffWindow, "", k.BuffWindow // its buff window's set again (buffwindow.go)
	// its offence and defence figures again (statfigures.go)
	p.StatFigures, p.statFiguresSent, p.statFiguresDue = k.StatFigures, "", k.StatFigures
	// its members' icons again (groupeffects.go)
	p.GroupEffects, p.GroupEffectsV2, p.groupEffectsSent, p.groupEffectsDue = k.GroupEffects, k.GroupEffectsV2, "", k.GroupEffects
	// its effects on creatures again (npcdebuffs.go)
	p.NPCDebuffs, p.npcDebuffsSent, p.npcDebuffsDue = k.NPCDebuffs, "", k.NPCDebuffs
	// the icons over creatures' heads again (npcoverhead.go)
	p.NPCOverhead, p.npcOverheadSent, p.npcOverheadDue = k.NPCOverhead, "", k.NPCOverhead
	p.RaidRoster, p.raidRosterSent, p.RaidRosterGroups, p.RaidRosterKinds = k.RaidRoster, "", k.RaidRosterGroups, k.RaidRosterKinds
	p.RaidWindows, p.raidStateSent = k.RaidWindows, "" // the state again at the next pass (raidrules.go)
	if k.DPSMeter {
		p.dps = &dpsMeter{layout: max(k.DPSMeterLayout, dpsMeterLayout)} // the next figure starts its fight (dpsmeter.go)
	}
	if k.FactionTrack != "" { // its standing again at the next pass (factiontrack.go)
		p.factionTrack = &factionTrack{asked: k.FactionTrack, name: w.resolveFactionTrackLocked(k.FactionTrack), due: true}
	}
	p.GM, p.HideGMTag, p.SubGM = k.GM, k.HideGMTag, k.SubGM
	p.DuelWindow = k.DuelWindow
	// its record's summary is read again (handlers/keep.go)
	p.RecordWindow = k.RecordWindow
	if k.PvP && w.pvpAllowed { // a server since turned off drops it
		p.pvp = pvpFlag{on: true, hold: now.Add(time.Duration(k.PvPHoldMS) * time.Millisecond)}
	}
	if k.AFK { // its away tag, from where it went away (afk.go)
		p.afk = afkState{on: true, msg: k.AFKMsg, at: [3]float32{p.X, p.Y, p.Z}}
		if k.AFKPlace != nil {
			p.afk.at = *k.AFKPlace
		}
	}
	p.Jumps = k.Jumps && w.jumpsAllowed // and its jumps (its client is told: handlers/keep.go)
	w.restoreFlyingLocked(p, k)
	w.restoreGMModesLocked(p, k.GMModes) // keepgm.go
	return true
}

// KeepView is sess's entity slots as the client has them.
func (w *World) KeepView(sess *session.Session) KeptView {
	w.mu.RLock()
	defer w.mu.RUnlock()
	vs, ok := sess.VisibilityState().(*VisibilityState)
	if !ok || vs == nil {
		return KeptView{}
	}
	k := KeptView{Next: vs.nextObjectID, Slots: make([]KeptSlot, len(vs.ChannelEntity))}
	for i, id := range vs.ChannelEntity {
		if id == 0 {
			continue
		}
		if npc, ok := w.NPCs[id]; ok {
			k.Slots[i] = KeptSlot{Kind: "npc", ID: uint32(id), Name: npc.Name, Object: vs.ChannelObjectID[i]}
		} else if b := w.plateBoardLocked(id); b != nil {
			// a board's name plate (boardplate.go): kept as its board's
			kind := "plate"
			if isBoardTitleID(id) {
				kind = "boardtitle"
			}
			k.Slots[i] = KeptSlot{Kind: kind, ID: uint32(b.ServerID), Name: b.Name, Object: vs.ChannelObjectID[i]}
		} else if w.ghosts[id] != nil {
			k.Slots[i] = KeptSlot{Kind: "ghost", ID: uint32(id), Object: vs.ChannelObjectID[i]}
		} else if p, ok := w.Players[id]; ok {
			k.Slots[i] = KeptSlot{Kind: "player", ID: p.CharServerID, Name: p.Name, Object: vs.ChannelObjectID[i]}
		}
	}
	return k
}

// RestoreView puts sess's entity slots back as its client has them, once
// every kept character is in the world again: each slot whose entity is in
// this world (an NPC of the row and name, not one made for the moment but a dungeon instance's or a trigger's; a
// player of the character and name) goes on describing it under the same id,
// and each other is taken away on the client (its channel holds the last
// value it sent: StateUpdateData.MarkRemoved). The next new entity gets an id
// past every one the client was given. It reports how many slots were kept
// and taken away.
func (w *World) RestoreView(sess *session.Session, k KeptView) (kept, gone int) {
	conn := sess.Connection()
	if conn == nil {
		return 0, 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	vs := GetOrCreateVisibility(sess)
	vs.fit(conn)
	vs.nextObjectID = max(vs.nextObjectID, k.Next)
	for i, s := range k.Slots {
		if s.Kind == "" || i >= len(vs.ChannelEntity) {
			continue
		}
		vs.nextObjectID = max(vs.nextObjectID, s.Object)
		var id EntityID
		switch s.Kind {
		case "npc":
			// a dungeon instance's creature is made again under its id (keepdungeon.go)
			// and a trigger's spawn under its id (keeptrigger.go)
			// one put on its row's new place is let go of (keepnpc.go): kept, the client
			// would slide it there from where it had it, at many times its run (Croc
			// Island's crocodiles at build215's restart, the owner, 2026-11-14: "a croc
			// that aggroed weird ... it charged very fast")
			if npc, ok := w.NPCs[EntityID(s.ID)]; ok && (!npc.Temporary || npc.Instance != 0 && IsDungeonWorld(npc.World) || npc.keptEvent) && npc.Name == s.Name &&
				!npc.keptMoved {
				id = npc.ServerID
			}
		case "plate":
			if b, ok := w.NPCs[EntityID(s.ID)]; ok && !b.Temporary && b.Name == s.Name && b.hasPlate() {
				id = plateID(b)
			}
		case "boardtitle":
			if b, ok := w.NPCs[EntityID(s.ID)]; ok && !b.Temporary && b.Name == s.Name && b.hasBoardTitle() {
				id = boardTitleID(b)
			}
		case "player":
			if p := w.playerByCharacterLocked(s.ID); p != nil && p.Name == s.Name {
				id = p.ServerID
			}
		}
		if id != 0 {
			vs.ChannelEntity[i], vs.ChannelObjectID[i] = id, s.Object
			kept++
			continue
		}
		vs.ChannelEntity[i], vs.ChannelObjectID[i] = 0, 0
		if state := conn.GetServerObject(i + 1); state != nil {
			state.MarkRemoved()
		}
		gone++
	}
	return kept, gone
}

// KeepGroups is every group of two players or more, by their characters.
func (w *World) KeepGroups() []KeptGroup {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []KeptGroup
	for _, g := range w.groups {
		k := KeptGroup{ID: g.ID, Flagged: g.flagged, Loot: g.rules.loot, LootSelected: g.rules.lootSelected}
		var subs map[EntityID]uint8 // a raid's groups inside it (raidsubgroups.go)
		if raidingLocked(g) {
			subs = w.subgroupsLocked(g)
		}
		for _, id := range g.Members {
			if p := w.Players[id]; p != nil {
				k.Members = append(k.Members, p.CharServerID)
				k.Order = append(k.Order, KeptGroupMember{Char: p.CharServerID})
				if subs != nil {
					k.Subs = append(k.Subs, subs[id])
				}
			} else if n := w.NPCs[id]; n.isMerc() && !n.Dead && n.merc.owner != nil {
				k.Order = append(k.Order, KeptGroupMember{Char: n.merc.owner.CharServerID, Merc: n.merc.slot})
			}
		}
		if p := w.Players[g.rules.helper]; p != nil {
			k.Helper = p.CharServerID
		}
		if p := w.Players[g.rules.assist]; p != nil {
			k.Assist = p.CharServerID
		}
		if len(k.Members) >= 2 || len(k.Members) == 1 && len(k.Order) >= 2 {
			out = append(out, k)
		}
	}
	return out
}

// RestoreGroups forms the kept groups again among the characters in the
// world, leader first as they were, any number of them; a group left with fewer
// than two is not formed. Each member's client is sent its roster by the group
// system (no roster sent yet), and a raid group's members are told nothing unless
// it stopped being one (raidChangedLocked). It returns how many groups were formed.
func (w *World) RestoreGroups(groups []KeptGroup) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.groups == nil {
		w.groups = map[uint32]*Group{}
	}
	n := 0
	var errs []string
	for _, k := range groups {
		if _, taken := w.groups[k.ID]; taken || k.ID == 0 {
			errs = append(errs, fmt.Sprintf("group %d: its id is taken", k.ID))
			continue
		}
		g := &Group{ID: k.ID, lastRoster: map[EntityID]string{}, raid: len(k.Members) > GroupWindowSize,
			flagged: k.Flagged, rules: raidRules{loot: k.Loot, lootSelected: k.LootSelected}}
		g.setDefaultLootLocked()
		for i, c := range k.Members {
			if p := w.playerByCharacterLocked(c); p != nil && p.GroupID == 0 {
				g.Members = append(g.Members, p.ServerID)
				if i < len(k.Subs) && k.Subs[i] > 0 {
					if g.subs == nil {
						g.subs = map[EntityID]uint8{}
					}
					g.subs[p.ServerID] = k.Subs[i]
				}
				if c == k.Helper && c != 0 {
					g.rules.helper = p.ServerID
				}
				if c == k.Assist && c != 0 {
					g.rules.assist = p.ServerID
				}
			}
		}
		players := len(g.Members)
		if len(k.Order) > 0 {
			g.Members = w.keptOrderLocked(g.Members, k.Order)
		}
		if players == 0 || len(g.Members) < 2 {
			continue
		}
		for _, id := range g.Members {
			if p := w.Players[id]; p != nil {
				p.GroupID = g.ID
			} else if n := w.NPCs[id]; n.isMerc() {
				n.merc.regroup = false // in its place again (keepmerc.go)
			}
		}
		w.groups[g.ID] = g
		w.nextGroupID = max(w.nextGroupID, g.ID)
		n++
	}
	if len(errs) > 0 {
		return n, fmt.Errorf("%v", errs)
	}
	return n, nil
}

// keptOrderLocked is a kept group's members in their kept order: players,
// the group's players formed again, each in its place, and the merc of each
// one's slot alive here (restored before the groups: keepmerc.go), in no
// group yet, in its. Must be called with the lock held.
func (w *World) keptOrderLocked(players []EntityID, order []KeptGroupMember) []EntityID {
	out := make([]EntityID, 0, len(order))
	for _, m := range order {
		p := w.playerByCharacterLocked(m.Char)
		if p == nil || !slices.Contains(players, p.ServerID) {
			continue
		}
		if m.Merc == 0 {
			if !slices.Contains(out, p.ServerID) {
				out = append(out, p.ServerID)
			}
			continue
		}
		ms := w.mercAtLocked(p, m.Merc)
		if ms == nil || slices.Contains(out, ms.npc.ServerID) || w.mercInAnyGroupLocked(ms) {
			continue
		}
		out = append(out, ms.npc.ServerID)
	}
	// a player Order missed (it cannot, but a member is never dropped)
	for _, id := range players {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// mercInAnyGroupLocked reports the merc a member of any group. Must be called
// with the lock held.
func (w *World) mercInAnyGroupLocked(ms *mercState) bool {
	for _, g := range w.groups {
		if groupHas(g, ms.npc.ServerID) {
			return true
		}
	}
	return false
}

// PlaceKeptDead puts a character that was dead when the restart came at its
// home (home: its bind point, else where a login starts), whole, as the
// respawn it was waiting for would have; the caller sends the dump.
func (w *World) PlaceKeptDead(sess *session.Session, x, y, z float32, world uint8) bool {
	p := w.SessionPlayer(sess)
	if p == nil {
		return false
	}
	_, _, ok := w.PlaceRespawn(p.ServerID, x, y, z, world)
	return ok
}
