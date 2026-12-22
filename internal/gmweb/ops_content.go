package gmweb

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/content"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/handlers"
)

// The content packs (package content; handlers/contentlock.go): what a shard
// keeps closed, opened and closed by a GM. Each change is an audited row change,
// in force at once; revert puts it back, as live (live.go liveContent).

// contentLocksShown is the most locks list_content_packs lists of one pack.
const contentLocksShown = 500

func (s *Server) registerContentOps() {
	s.addOp(&Op{
		Name: "list_content_packs", Title: "Content packs", Scope: scopeRead,
		Description: "The content packs: each one's name, title, whether it is locked, and how many worlds, NPCs, quests, " +
			"items, spells, recipes, triggers, races and classes it holds, and its level cap. A thing is locked while any " +
			"locked pack names it. With pack, that pack's own locks too (of one kind with kind), named, at most 500. " +
			"No packs: nothing is locked. Class masteries are never locked.",
		Input: obj(map[string]any{
			"pack": str("one pack, its locks listed"),
			"kind": str("only locks of this kind: " + content.KindList()),
		}),
		Handler: func(c *opCtx) (any, error) {
			var req struct{ Pack, Kind string }
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			packs, err := c.s.d.DB.ContentPacks()
			if err != nil {
				return nil, err
			}
			list := []map[string]any{}
			for _, p := range packs {
				if req.Pack != "" && p.Pack != req.Pack {
					continue
				}
				list = append(list, map[string]any{"pack": p.Pack, "title": p.Title, "locked": p.Locked, "sort": p.Sort,
					"note": p.Note, "changed": p.Changed, "changed_by": p.ChangedBy, "counts": p.Counts,
					"level_cap": p.LevelCap, "holds": handlers.ContentCounts(p)})
			}
			out := map[string]any{"packs": list}
			if req.Pack == "" {
				return out, nil
			}
			if len(list) == 0 {
				return nil, badRequest("there is no content pack %q", req.Pack)
			}
			kind := content.Kind("")
			if req.Kind != "" {
				if kind, err = content.ParseKind(req.Kind); err != nil {
					return nil, badRequest("%v", err)
				}
			}
			locks, n, err := c.s.d.DB.ContentLocksOf(req.Pack, kind, contentLocksShown)
			if err != nil {
				return nil, err
			}
			rows := []map[string]any{}
			for _, l := range locks {
				name := c.s.d.DB.ContentRefName(l.Kind, l.Ref)
				ref := any(l.Ref)
				if l.Kind == content.Feature {
					ref = name
				}
				rows = append(rows, map[string]any{"kind": l.Kind, "ref": ref, "name": name})
			}
			out["locks"], out["total"] = rows, n
			return out, nil
		},
	})
	s.addOp(&Op{
		Name: "set_content_pack", Title: "Lock or unlock a content pack", Scope: scopeWrite,
		Description: "Lock (locked true) or unlock (false) a content pack. In force at once, no restart: an unlocked pack's " +
			"NPCs come into the world, its quests are offered, its worlds open; a locked one's NPCs leave (one in a fight " +
			"when the fight is over, a dead one stays dead) and characters in its worlds are sent home. announce tells " +
			"everyone in the world of an unlock; off unless asked. Audited; revert undoes it.",
		Input: obj(map[string]any{
			"pack":     str("the pack's name (list_content_packs)"),
			"locked":   boolean("true locks it, false opens it"),
			"announce": boolean("tell everyone in the world of an unlock; default false"),
		}, "pack", "locked"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Pack     string
				Locked   *bool
				Announce bool
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if req.Locked == nil {
				return nil, badRequest("say locked: true or false")
			}
			p, changed, audit, now, err := handlers.SetContentPack(c.s.d.DB, c.s.d.World, c.s.d.Sessions, c.gmEdit(), req.Pack, *req.Locked, req.Announce)
			if errors.Is(err, database.ErrNoContentPack) {
				return nil, badRequest("there is no content pack %q", req.Pack)
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{"pack": p.Pack, "title": p.Title, "locked": p.Locked, "changed": changed, "audit": audit, "live": now}, nil
		},
	})
	s.addOp(&Op{
		Name: "set_content_lock", Title: "Add or remove a lock in a pack", Scope: scopeWrite,
		Description: "Put one thing in a content pack (on true) or take it out (false), in force at once. kind is one of " +
			content.KindList() + "; ref is a world's id, the level cap, a race's or class's id, an NPC row's id, a questid, " +
			"an item's patternid, a spellid, a recipe's id, a trigger's slot, or a feature's name (vampire, were, christmas). Class masteries cannot be locked. " +
			"A new pack is an insert_row into contentpacks. Audited; revert undoes it.",
		Input: obj(map[string]any{
			"pack": str("the pack's name"), "kind": str("what ref names"),
			"ref": map[string]any{"type": []string{"integer", "string"}, "description": "the thing's id; a feature's name"}, "on": boolean("true adds the lock, false removes it"),
		}, "pack", "kind", "ref", "on"),
		Handler: func(c *opCtx) (any, error) {
			var req struct {
				Pack, Kind string
				Ref        any
				On         *bool
			}
			if err := c.decode(&req); err != nil {
				return nil, err
			}
			if req.Ref == nil || req.On == nil {
				return nil, badRequest("say ref and on")
			}
			kind, err := content.ParseKind(req.Kind)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			ref, err := lockRef(kind, req.Ref)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			changed, audit, err := c.s.d.DB.SetContentLock(c.gmEdit(), req.Pack, kind, ref, *req.On)
			if errors.Is(err, database.ErrNoContentPack) {
				return nil, badRequest("there is no content pack %q", req.Pack)
			}
			if err != nil {
				return nil, err
			}
			out := map[string]any{"pack": req.Pack, "kind": kind, "ref": req.Ref, "on": *req.On, "changed": changed,
				"audit": audit, "name": c.s.d.DB.ContentRefName(kind, ref)}
			if changed {
				out["live"] = c.s.liveContent()
			}
			return out, nil
		},
	})
}

// lockRef is a lock's ref as a call names it: an id, or a feature's name.
func lockRef(kind content.Kind, raw any) (int64, error) {
	if kind == content.Feature {
		return content.ParseFeature(fmt.Sprint(raw))
	}
	n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(raw)), 10, 64)
	if f, ok := raw.(float64); ok && f == float64(int64(f)) {
		n, err = int64(f), nil
	}
	if err != nil {
		return 0, fmt.Errorf("ref %v is no id", raw)
	}
	return n, nil
}

// gmEdit is the caller as the audit log names it.
func (c *opCtx) gmEdit() database.GMEdit {
	return database.GMEdit{AccountID: c.a.AccountID, Username: c.a.Username, Via: c.a.Via, IP: c.a.IP}
}
