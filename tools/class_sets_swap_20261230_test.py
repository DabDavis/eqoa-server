"""tools/class_sets_swap_20261230.py on a small database of the tables it touches."""
import json
import sqlite3
import unittest
from contextlib import redirect_stdout
from io import StringIO
from unittest import mock

import class_sets_swap_20261230 as t

PAL, MNK, CL, WIZ = 2, 4, 9, 13
BEFORE, AFTER = "2026-12-26T19:00:00Z", "2026-12-28T10:00:00Z"
OLD = 9000000  # what a quest gave before December 26: 9000000 + quest * 100 + class, where nothing else is said


def right(quest, cls):
    return t.REWARDS[quest]["items"][cls]


def was(quest, cls):
    return t.REWARDS[quest]["was"][0][cls]


class Swap(unittest.TestCase):
    def setUp(self):
        self.db = db = sqlite3.connect(":memory:", isolation_level=None)
        db.executescript("""
            CREATE TABLE itempattern (patternid INTEGER PRIMARY KEY, itemname, equipslot, maxhp, maxstack);
            CREATE TABLE characters (serverid INTEGER PRIMARY KEY, charName, tclass, hardcore);
            CREATE TABLE charquests (serverid, questid, done, updated);
            CREATE TABLE charinventory (itemid INTEGER PRIMARY KEY AUTOINCREMENT, serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber);
            CREATE TABLE queststeps (questid, step, byclass);
            CREATE TABLE quest_rewards_1226_log (tbl, ref, col, before, after);
            CREATE TABLE mail_grams (id INTEGER PRIMARY KEY, owner, owner_id, sender, sender_id, recipients, subject, body, sent, seen, returned);
            CREATE TABLE gm_audit (id INTEGER PRIMARY KEY, at, accountid, username, via, ip, action, tbl, rowkey, before, after, detail);""")
        self.old = {(100776, CL): right(100777, CL), (100776, PAL): was(100776, PAL), (100779, PAL): was(100776, PAL)}
        for quest, r in t.REWARDS.items():
            by = {str(c): {"items": str(p)} for c, p in enumerate(r["items"])}
            db.execute("INSERT INTO queststeps VALUES (?, ?, ?)", (quest, r["step"], json.dumps(by)))
            for pid in {*r["items"], *r["was"][0], *(OLD + quest % 1000 * 100 + c for c in range(15))}:
                db.execute("INSERT OR IGNORE INTO itempattern VALUES (?, ?, ?, ?, 1)", (pid, f"Piece {pid}", pid % 5, 7000 + pid % 7))
        self.logs()

    def tearDown(self):
        self.db.close()

    def logs(self):
        """December 26's log: what each quest gave before."""
        self.db.execute("DELETE FROM quest_rewards_1226_log")
        for quest, r in t.REWARDS.items():
            olds = {str(c): {"items": str(self.old.get((quest, c), OLD + quest % 1000 * 100 + c)), "spells": "7"} for c in range(15)}
            self.db.execute("INSERT INTO quest_rewards_1226_log VALUES ('queststeps', ?, 'byclass', ?, '')", (f"{quest}/{r['step']}", json.dumps(olds)))

    def char(self, sid, cls, *quests, hardcore=0):
        self.db.execute("INSERT INTO characters VALUES (?, ?, ?, ?)", (sid, f"Name{sid}", cls, hardcore))
        for quest, at in quests:
            self.db.execute("INSERT INTO charquests VALUES (?, ?, 1, ?)", (sid, quest, at))

    def gives(self, sid, pid, equiploc=-1, location=0, hp=5):
        return self.db.execute("INSERT INTO charinventory (serverid, stackleft, remainHP, remaincharge, patternid, equiploc, location, listnumber) "
                               "VALUES (?, 1, ?, 3, ?, ?, ?, 9)", (sid, hp, pid, equiploc, location)).lastrowid

    def row(self, item):
        return self.db.execute("SELECT serverid, patternid, stackleft, remainHP, remaincharge, equiploc, location, listnumber FROM charinventory WHERE itemid = ?", (item,)).fetchone()

    def everything(self):
        return [self.db.execute(f"SELECT * FROM {x} ORDER BY 1").fetchall() for x in ("charinventory", "itempattern", "queststeps", "charquests", "characters")]

    def whole(self, pid):
        return 7000 + pid % 7

    def slot(self, a, b):
        """Give a and b one slot (True) or two."""
        self.db.execute("UPDATE itempattern SET equipslot = 11 WHERE patternid = ?", (a,))
        self.db.execute("UPDATE itempattern SET equipslot = 11 WHERE patternid = ?", (b,))

    def test_the_piece_for_the_one_in_its_place(self):
        """The same row, whole, where it lay; worn on only where the slot is the same."""
        self.char(1, PAL, (100776, AFTER), (100777, AFTER), (100779, AFTER))
        a, b, c = was(100776, PAL), was(100777, PAL), was(100779, PAL)
        self.slot(b, right(100777, PAL))
        self.db.execute("UPDATE itempattern SET equipslot = 3 WHERE patternid = ?", (a,))
        self.db.execute("UPDATE itempattern SET equipslot = 4 WHERE patternid = ?", (right(100776, PAL),))
        worn, same, bank = self.gives(1, a, equiploc=3), self.gives(1, b, equiploc=11), self.gives(1, c, location=1)
        other = self.gives(1, 77, equiploc=5)
        changes, left, _, sent = t.apply(self.db)
        self.assertEqual((len(changes), +left, sent), (3, {}, 1))
        for item, quest, loc, place in ((worn, 100776, -1, 0), (same, 100777, 11, 0), (bank, 100779, -1, 1)):
            pid = right(quest, PAL)
            self.assertEqual(self.row(item), (1, pid, 1, self.whole(pid), 0, loc, place, 9), quest)
        self.assertEqual(self.row(other), (1, 77, 1, 5, 3, 5, 0, 9))
        self.assertEqual(self.db.execute("SELECT action, tbl, rowkey, before, after FROM gm_audit ORDER BY id LIMIT 1").fetchone(),
                         ("update", "charinventory", json.dumps({"itemid": worn}),
                          json.dumps({"patternid": a, "stackleft": 1, "remainHP": 5, "remaincharge": 3, "equiploc": 3}),
                          json.dumps({"patternid": right(100776, PAL), "stackleft": 1, "remainHP": self.whole(right(100776, PAL)), "remaincharge": 0, "equiploc": -1})))
        self.assertEqual(self.db.execute("SELECT COUNT(*) FROM gm_audit").fetchone(), (3,))

    def test_only_who_finished_it(self):
        """Another's, another class's and a quest not finished: none of them."""
        pid = was(100776, PAL)
        self.char(1, PAL)
        self.char(2, MNK, (100776, AFTER))
        self.char(3, PAL)
        self.db.execute("INSERT INTO charquests VALUES (3, 100776, 0, ?)", (AFTER,))
        for sid in (1, 2, 3):
            self.gives(sid, pid)
        before = self.everything()
        changes, left, _, _ = t.apply(self.db)
        self.assertEqual((changes, +left), ([], {"owed, and no longer held": 1}))
        self.assertEqual(self.everything(), before)

    def test_a_copy_theirs_by_right_stays(self):
        """The same item given wrongly by one quest and rightly by another: with one copy none goes, with two one."""
        wrong = self.old[100776, CL]  # what 100776 gave before December 26, and 100777 gives by right
        self.assertEqual(wrong, was(100777, CL))
        for sid, copies in ((1, 1), (2, 2)):
            self.char(sid, CL, (100776, BEFORE), (100777, AFTER))
            for _ in range(copies):
                self.gives(sid, wrong)
        changes, left, _, _ = t.apply(self.db)
        self.assertEqual([c[0] for c in changes], [2])
        self.assertEqual(+left, {"owed, and no longer held": 1})
        self.assertEqual(sorted(r[0] for r in self.db.execute("SELECT patternid FROM charinventory WHERE serverid = 2")), sorted([wrong, right(100776, CL)]))

    def test_the_copy_worn_is_the_one_kept(self):
        wrong = self.old[100776, CL]
        self.char(1, CL, (100776, BEFORE), (100777, AFTER))
        worn, spare = self.gives(1, wrong, equiploc=7), self.gives(1, wrong)
        t.apply(self.db)
        self.assertEqual((self.row(worn)[1], self.row(worn)[5], self.row(spare)[1]), (wrong, 7, right(100776, CL)))

    def test_one_copy_for_two_quests(self):
        """Two quests gave the same item and one is left: one piece for it, the first quest's."""
        self.assertEqual(self.old[100776, PAL], self.old[100779, PAL])
        self.char(1, PAL, (100776, BEFORE), (100779, "2026-12-26T18:00:00Z"))
        item = self.gives(1, self.old[100776, PAL])
        changes, left, _, _ = t.apply(self.db)
        self.assertEqual((len(changes), +left), (1, {"owed, and no longer held": 1}))
        self.assertEqual(self.row(item)[1], right(100779, PAL))
        t.undo(self.db, "Name1")  # put back at the player's wish: not for the other quest either
        self.assertEqual(t.apply(self.db)[0], [])

    def test_each_quest_its_own_item(self):
        """Finished in another order than the quests' numbers: still the item a quest gave for that quest's piece."""
        self.char(1, PAL, (100776, "2026-12-28T12:00:00Z"), (100777, "2026-12-28T11:00:00Z"), (100779, AFTER))
        rows = {q: self.gives(1, was(q, PAL)) for q in (100776, 100777, 100779)}
        t.apply(self.db)
        self.assertEqual({q: self.row(i)[1] for q, i in rows.items()}, {q: right(q, PAL) for q in rows})

    def test_what_the_quests_did_not_give(self):
        """A piece is owed whose item is sold: a second copy of another, bought, is not taken for it, now or later."""
        self.char(1, PAL, (100776, AFTER), (100777, AFTER))
        self.char(2, CL, (100777, AFTER), (100776, AFTER))
        mine = [self.gives(1, was(100776, PAL)) for _ in range(2)]
        theirs = [self.gives(2, right(100777, CL)) for _ in range(2)]
        self.assertEqual(was(100777, CL), right(100777, CL))
        changes, left, _, _ = t.apply(self.db)
        self.assertEqual(([c[3] for c in changes], +left), ([mine[0]], {"owed, and no longer held": 2}))
        self.assertEqual({self.row(i)[1] for i in theirs}, {right(100777, CL)})
        self.gives(1, was(100776, PAL))
        self.assertEqual(t.apply(self.db)[0], [])

    def test_quests_that_gave_one_anothers_pieces(self):
        """Three quests each gave the next one's piece: only the last is no piece of theirs, and goes for the one owed."""
        a, b, c = 100775, 100776, 100777
        self.old.update({(a, WIZ): right(b, WIZ), (b, WIZ): right(c, WIZ), (c, WIZ): OLD})
        self.db.execute("INSERT INTO itempattern VALUES (?, 'Stray', 5, 7000, 1)", (OLD,))
        self.logs()
        self.char(1, WIZ, *((q, BEFORE) for q in (a, b, c)))
        one, two, three = (self.gives(1, pid) for pid in (right(b, WIZ), right(c, WIZ), OLD))
        changes, left, _, _ = t.apply(self.db, earlier=True)
        self.assertEqual([(x[2], x[3]) for x in changes], [(a, three)])
        self.assertEqual([self.row(i)[1] for i in (one, two, three)], [right(b, WIZ), right(c, WIZ), right(a, WIZ)])
        self.assertEqual(+left, {})

    def test_what_is_left_out_is_kept_for_it(self):
        """The item of a quest left out is not taken for another quest's piece."""
        self.char(1, CL, (100775, BEFORE), (100776, BEFORE))  # 100775 put right on December 26, 100776 not
        item = self.gives(1, OLD + 775 * 100 + CL)
        changes, left, _, _ = t.apply(self.db)
        self.assertEqual((changes, +left), ([], {"given before December 26, the class put right that day": 1, "owed, and no longer held": 1}))
        self.assertEqual(self.row(item)[1], OLD + 775 * 100 + CL)

    def test_one_who_has_the_right_piece(self):
        self.char(1, PAL, (100776, AFTER))
        item = self.gives(1, was(100776, PAL))
        self.gives(1, right(100776, PAL), location=1)
        changes, left, _, sent = t.apply(self.db)
        self.assertEqual((changes, +left, sent), ([], {}, 0))
        self.assertEqual(self.row(item)[1], was(100776, PAL))

    def test_before_december_26(self):
        """What a quest gave then is what they hold: a class put right that day only with --earlier."""
        self.char(1, CL, (100775, BEFORE))   # put right on December 26
        self.char(2, WIZ, (100776, BEFORE))  # changed that day; still not its own then, or put right
        self.char(3, CL, (100775, AFTER))
        gave = OLD + 775 * 100 + CL
        a, b = self.gives(1, gave), self.gives(2, OLD + 776 * 100 + WIZ)
        c = self.gives(3, gave)  # from elsewhere: the quest gave the right one
        self.assertEqual(was(100775, CL), right(100775, CL))
        changes, left, _, _ = t.apply(self.db)
        kept = 1 + (was(100776, WIZ) == right(100776, WIZ))
        self.assertEqual((len(changes), left["given before December 26, the class put right that day"]), (2 - kept, kept))
        self.assertEqual(self.row(a)[1], gave)
        t.apply(self.db, earlier=True)
        self.assertEqual((self.row(a)[1], self.row(b)[1], self.row(c)[1]), (right(100775, CL), right(100776, WIZ), gave))

    def test_the_letters(self):
        """One a character, naming each piece; none to a Hardcore character or a full box, whose pieces are swapped too."""
        for sid, hardcore in ((1, 0), (2, 1), (3, 0)):
            self.char(sid, MNK, *((q, AFTER) for q in t.REWARDS if was(q, MNK) != right(q, MNK)), hardcore=hardcore)
            for q in t.REWARDS:
                if was(q, MNK) != right(q, MNK):
                    self.gives(sid, was(q, MNK))
        self.db.executemany("INSERT INTO mail_grams (owner) VALUES (?)", [("name3",)] * 100)
        changes, _, _, sent = t.apply(self.db)
        n = sum(was(q, MNK) != right(q, MNK) for q in t.REWARDS)
        self.assertEqual((len(changes), sent), (3 * n, 1))
        owner, oid, sender, to, subject, body, seen = self.db.execute("SELECT owner, owner_id, sender, recipients, subject, body, seen FROM mail_grams WHERE sender IS NOT NULL").fetchone()
        self.assertEqual((owner, oid, sender, to, subject, seen), ("name1", 1, "Dev Team", "Name1", "Your quest armor", 0))
        for q in t.REWARDS:
            if was(q, MNK) != right(q, MNK):
                self.assertIn(f"Piece {right(q, MNK)} (for Piece {was(q, MNK)})", body)
        self.assertLessEqual(len(body), 800)

    def test_again_and_back(self):
        """A second run takes nothing more; the undo puts back what it was; one character's undo is for good."""
        for sid in (1, 2):
            self.char(sid, PAL, (100776, AFTER), (100779, AFTER))
            self.gives(sid, was(100776, PAL), equiploc=3)
            self.gives(sid, was(100779, PAL), location=1)
        before = self.everything()
        self.assertEqual(len(t.apply(self.db)[0]), 4)
        self.gives(1, was(100776, PAL))  # bought another since
        self.assertEqual(len(t.apply(self.db)[0]), 0)
        self.db.execute("DELETE FROM charinventory WHERE itemid = 5")
        self.assertEqual(t.undo(self.db), (4, []))
        self.assertEqual(self.db.execute("SELECT COUNT(*) FROM mail_grams").fetchone(), (0,))
        back = self.everything()
        self.assertEqual([r[5:7] for r in back[0]], [r[5:7] for r in before[0]])  # item and worn or not
        self.assertEqual(back, before)
        t.apply(self.db)
        self.assertEqual(t.undo(self.db, "name2"), (2, []))
        self.assertEqual(sorted(r[1] for r in self.db.execute("SELECT serverid, patternid FROM charinventory WHERE serverid = 2")), sorted([was(100776, PAL), was(100779, PAL)]))
        changes, left, _, _ = t.apply(self.db, earlier=True)
        self.assertEqual((changes, +left), ([], {}))
        self.db.execute("UPDATE charinventory SET patternid = 77 WHERE itemid = 1")
        done, left = t.undo(self.db)
        self.assertEqual((done, len(left)), (1, 1))
        self.assertEqual(self.row(1)[1], 77)

    def test_another_worn_since(self):
        """Put back while another piece is worn where the old one was: it goes to the pack."""
        self.char(1, PAL, (100776, AFTER), (100779, AFTER))
        a, b = self.gives(1, was(100776, PAL), equiploc=3), self.gives(1, was(100779, PAL), equiploc=6)
        t.apply(self.db)
        self.gives(1, 77, equiploc=3)
        self.gives(1, 78, equiploc=6, location=1)  # a bank's row is not worn
        self.assertEqual(t.undo(self.db), (2, []))
        self.assertEqual((self.row(a)[5], self.row(b)[5]), (-1, 6))

    def test_worn_since(self):
        """Put back while the new piece is worn: the old one of another slot is not left in that slot."""
        self.char(1, PAL, (100776, AFTER))
        item = self.gives(1, was(100776, PAL), equiploc=3)
        self.db.execute("UPDATE itempattern SET equipslot = 3 WHERE patternid = ?", (was(100776, PAL),))
        self.db.execute("UPDATE itempattern SET equipslot = 4 WHERE patternid = ?", (right(100776, PAL),))
        t.apply(self.db)
        self.db.execute("UPDATE charinventory SET equiploc = 4, remainHP = 17 WHERE itemid = ?", (item,))
        self.assertEqual(t.undo(self.db), (1, []))
        self.assertEqual(self.row(item)[1:6], (was(100776, PAL), 1, 5, 3, -1))

    def test_finished_after_the_update(self):
        """The quests give the right piece from the restart on: one finished then who sold it keeps what they have."""
        self.char(1, PAL, (100776, AFTER))
        self.gives(1, was(100776, PAL))
        with mock.patch.object(t.time, "time", return_value=1798621200):  # 2026-12-30 09:00:00
            t.apply(self.db)
        self.char(2, PAL, (100776, "2026-12-30T09:01:30Z"))
        self.char(3, PAL, (100776, "2026-12-30T09:05:00Z"))
        early, late = self.gives(2, was(100776, PAL)), self.gives(3, was(100776, PAL))
        self.assertEqual([c[0] for c in t.apply(self.db)[0]], [2])
        self.assertEqual((self.row(early)[1], self.row(late)[1]), (right(100776, PAL), was(100776, PAL)))

    def test_refusals(self):
        """Not before the quests give the pieces, nor on a server without December 26's log."""
        self.db.execute("UPDATE queststeps SET byclass = replace(byclass, ?, ?) WHERE questid = 100776", (str(right(100776, PAL)), str(was(100776, PAL))))
        with self.assertRaisesRegex(SystemExit, "class_sets_20261230.py --apply first"):
            t.apply(self.db)
        self.db.execute("DROP TABLE quest_rewards_1226_log")
        with self.assertRaisesRegex(SystemExit, "no table quest_rewards_1226_log"):
            t.plan(self.db)

    def test_the_command(self):
        import os
        import tempfile
        path = os.path.join(tempfile.mkdtemp(), "x.db")
        self.char(1, PAL, (100776, AFTER))
        self.gives(1, was(100776, PAL))
        disk = sqlite3.connect(path)
        self.db.backup(disk)
        disk.close()

        def run(*args):
            out = StringIO()
            with mock.patch("sys.argv", ["x", "--db", path, *args]), redirect_stdout(out):
                t.main()
            return out.getvalue()
        self.assertIn("1 pieces of 1 characters to swap", run())
        self.assertIn("1 pieces of 1 characters to swap", run())
        self.assertIn("1 pieces of 1 characters swapped, 1 tell-grams", run("--apply"))
        self.assertIn("0 pieces of 0 characters", run("--apply"))
        self.assertIn("1 pieces put back", run("--undo"))


if __name__ == "__main__":
    unittest.main()
