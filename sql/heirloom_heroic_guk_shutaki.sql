-- Run on Heirloom with the dedicated Guk test board release. Safe to run again.
-- Assign item IDs at installation so another release can allocate its own IDs.
BEGIN IMMEDIATE;
CREATE TEMP TABLE shutaki_forms(item TEXT PRIMARY KEY, form TEXT, body INTEGER, pool TEXT UNIQUE, chance REAL);
INSERT INTO shutaki_forms VALUES
 ('Shutaki''s Sporeprint', 'Shutaki', 3903892936, 'heroic guk shutaki pale illusion', 0.1),
 ('Veil of the Bluecap', 'Bluecap Fungusman', 1246595323, 'heroic guk shutaki blue illusion', 5.0),
 ('Veil of the Redcap', 'Redcap Fungusman', 1484041468, 'heroic guk shutaki red illusion', 1.0);
CREATE TEMP TABLE shutaki_guard(ok INTEGER NOT NULL CHECK(ok=1));
INSERT OR ROLLBACK INTO shutaki_guard SELECT EXISTS(
 SELECT 1 FROM npcs WHERE id=166170 AND world=14 AND npc_name='Shutaki');
-- Existing names and tables may only be reused by this release.
INSERT OR ROLLBACK INTO shutaki_guard SELECT NOT EXISTS(
 SELECT 1 FROM shutaki_forms f JOIN itempattern p ON p.itemname=f.item COLLATE NOCASE
 LEFT JOIN itemeffect e USING(patternid) WHERE coalesce(e.source,'')!='heroic-guk-shutaki');
INSERT OR ROLLBACK INTO shutaki_guard SELECT NOT EXISTS(
 SELECT 1 FROM shutaki_forms f JOIN loottables l ON l.tablename=f.pool
 WHERE l.source!='heroic-guk-shutaki');
INSERT OR ROLLBACK INTO shutaki_guard SELECT NOT EXISTS(
 SELECT 1 FROM shutaki_forms f JOIN npcloot n ON n.tablename=f.pool
 WHERE n.source!='heroic-guk-shutaki' OR n.npc_name!='heroic guk test shutaki');

INSERT INTO itempattern(itemname,itemdesc,itemcost,unk1,itemicon,unk2,equipslot,unk3,trade,rent,unk4,
 attacktype,weapondamage,unk5,levelreq,maxstack,maxhp,duration,classuse,raceuse,procanim,lore,unk6,
 craft,model,color,str,sta,agi,wis,dex,cha,intelligence,HPMAX,POWMAX,PoT,HoT,AC,PR,DR,FR,CR,LR,AR,weaponproc,fish)
SELECT f.item,'Use to take the form of '||f.form||' for 30 minutes. Unlimited uses.',
 0,0,1577500738,0,-1,0,0,1,0,0,0,0,1,1,0,80,32767,32767,2,0,0,0,0,4294967295,
 0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0
FROM shutaki_forms f WHERE NOT EXISTS(SELECT 1 FROM itempattern p WHERE p.itemname=f.item);

INSERT INTO itemeffect(patternid,line,name,icon,body,charges,cooldown,source)
SELECT p.patternid,'Self, Unlimited Uses, 30min','Illusion: '||f.form,1507275072,f.body,0,0,'heroic-guk-shutaki'
FROM shutaki_forms f JOIN itempattern p ON p.itemname=f.item
WHERE NOT EXISTS(SELECT 1 FROM itemeffect e WHERE e.patternid=p.patternid);
INSERT INTO loottables(tablename,patternid,weight,minlevel,maxlevel,source)
SELECT f.pool,p.patternid,1,1,100,'heroic-guk-shutaki'
FROM shutaki_forms f JOIN itempattern p ON p.itemname=f.item
WHERE NOT EXISTS(SELECT 1 FROM loottables l WHERE l.tablename=f.pool);
INSERT INTO npcloot(npc_name,tablename,chance,rolls,note,source)
SELECT 'heroic guk test shutaki',f.pool,f.chance,1,'Heroic Shutaki illusion','heroic-guk-shutaki'
FROM shutaki_forms f WHERE NOT EXISTS(SELECT 1 FROM npcloot n WHERE n.npc_name='heroic guk test shutaki' AND n.tablename=f.pool);

INSERT OR ROLLBACK INTO shutaki_guard SELECT count(*)=3 FROM shutaki_forms f
 JOIN itempattern p ON p.itemname=f.item AND p.trade=0 AND p.rent=1
 JOIN itemeffect e ON e.patternid=p.patternid AND e.body=f.body AND e.charges=0 AND e.line='Self, Unlimited Uses, 30min'
 JOIN loottables l ON l.tablename=f.pool AND l.patternid=p.patternid AND 66 BETWEEN l.minlevel AND l.maxlevel
 JOIN npcloot n ON n.npc_name='heroic guk test shutaki' AND n.tablename=f.pool AND n.chance=f.chance AND n.rolls=1;
DROP TABLE shutaki_guard;
DROP TABLE shutaki_forms;
COMMIT;
