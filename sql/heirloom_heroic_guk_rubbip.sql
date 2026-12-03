-- Build a separate combat template for Rubbip's pet in the Guk test instance.
-- Public NPC rows, pet assignments and combat templates are shared inputs.
BEGIN IMMEDIATE;
CREATE TEMP TABLE rubbip_guard(ok INTEGER NOT NULL CHECK (ok=1));

INSERT OR ROLLBACK INTO rubbip_guard SELECT EXISTS (
  SELECT 1 FROM npcs owner
  JOIN npcpets p ON p.owner='#166193' AND p.template_row=166200
  JOIN npcs pet ON pet.id=p.template_row AND pet.world=owner.world
  JOIN npctemplate t ON t.name='#166200' AND t.template='heroic guk howling death'
  JOIN classtemplates c ON c.name=t.template
  WHERE owner.id=166193 AND owner.world=14 AND owner.npc_name='Rubbip'
    AND p.count=1 AND p.level_offset=0 AND p.pet='howling death'
    AND pet.npc_name='Howling Death'
    AND NOT EXISTS (SELECT 1 FROM npcpets other WHERE other.template_row=166200 AND other.owner!=p.owner)
    AND NOT EXISTS (SELECT 1 FROM npctemplate other WHERE other.template=t.template AND other.name!=t.name)
);
-- The level-60 necromancer spell, its red cloud body, three pinned spells and melee proc.
INSERT OR ROLLBACK INTO rubbip_guard SELECT EXISTS (
  SELECT 1 FROM petstats s JOIN pettemplate p ON p.spell='swarming death' AND p.weapon=0
  JOIN classtemplates t ON t.name=p.template
  WHERE s.spellid=700823 AND s.name='Swarming Death' AND s.model=1851657770
    AND t.proc_name='Swarming Sting' AND t.proc_chance>0
    AND (SELECT count(DISTINCT spellid) FROM spellpattern
         JOIN json_each(s.abilities) a ON spellid=json_extract(a.value,'$.spell_id')
         WHERE spellid IN (905100,905101,905102))=3
);

INSERT OR ROLLBACK INTO rubbip_guard SELECT NOT EXISTS (
  SELECT 1 FROM classtemplates WHERE name='heroic guk test swarming death' AND source!='heroic-guk-test'
);
CREATE TEMP TABLE rubbip_test AS
  SELECT * FROM classtemplates WHERE name='heroic guk howling death';
UPDATE rubbip_test SET name='heroic guk test swarming death',
  note='Swarming Death for Rubbip in the Heroic Guk test board instance', source='heroic-guk-test',
  abilities=(SELECT abilities FROM petstats WHERE spellid=700823),
  (class,proc_chance,proc_damage,proc_name,proc_resist)=
  (SELECT t.class,t.proc_chance,t.proc_damage,t.proc_name,t.proc_resist FROM pettemplate p
   JOIN classtemplates t ON t.name=p.template WHERE p.spell='swarming death' AND p.weapon=0);
INSERT INTO classtemplates SELECT * FROM rubbip_test
  WHERE NOT EXISTS (SELECT 1 FROM classtemplates WHERE name='heroic guk test swarming death');
DROP TABLE rubbip_test;
DROP TABLE rubbip_guard;
COMMIT;
