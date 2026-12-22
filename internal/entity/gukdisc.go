package entity

// The client already has these bodies. The wisps are the same four used
// for capture-the-flag stands and shrines. The mushroom grows in Guk.
// Keep the name in a saved pull so a restart only uses known disc bodies.
type gukBody string

const (
	gukWisp       gukBody = "wisp"
	gukEmber      gukBody = "ember wisp"
	gukDusk       gukBody = "dusk wisp"
	gukMending    gukBody = "mending wisp"
	gukMist       gukBody = "toxic mist"
	gukChest      gukBody = "chest"
	gukSkullStone gukBody = "skull headstone"
	gukMushroom   gukBody = "guk mushroom"
)

var gukDiscBodies = map[gukBody]int64{
	// CHAR.ESF
	gukWisp:       0x8143DC70,
	gukEmber:      0xF97FD9FC,
	gukDusk:       0x4446A60B,
	gukMending:    0xC5F3788D,
	gukMist:       0x6E5E0E2A,
	gukChest:      0x3B09103E,
	gukSkullStone: 0x6DE5B2CC,
	// TUNARIA.ESF, zone 157. The original cap is only 0.23m tall.
	gukMushroom: 0xE40659E8,
}

// Original SPELLFX.CSF SpellEffect IDs.
const (
	gukLightningFX uint32 = 0x3EDC6557 // Fingers of Thunder
	gukPoisonFX    uint32 = 0x54732DDC // Poison Field
	gukTauntFX     uint32 = 0xCF9E162A // Taunt
	gukRallyFX     uint32 = 0x64BE409C // Jakai's Rallying Cry
)
