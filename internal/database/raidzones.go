package database

import "strings"

// raidzones.go — which places are raid zones and which names are raids' own creatures,
// for rules that leave raids out (entity/lowhealthrun.go). The areas and the names are the
// raid stages' (RaidStages), whether a shard ever closes one or not, and Lady Vox's keep,
// which is no stage.

// RaidZoneSolusek is Solusek's Eye's name, as its stage's; RaidZoneVox Lady Vox's keep's.
const (
	RaidZoneSolusek = "solusek"
	RaidZoneVox     = "vox"
)

// voxKeep is Lady Vox's keep in Permafrost, from its outer gate in: not the snow round it.
var voxKeep = RaidArea{0, 4150, 4150, 5750, 4765}

func (a RaidArea) holds(world int, x, z float64) bool {
	return a.World == world && x >= a.X1 && x < a.X2 && z >= a.Z1 && z < a.Z2
}

// RaidZoneAt is the name of the raid zone a place is in, "" for none.
func RaidZoneAt(world int, x, z float64) string {
	for _, s := range RaidStages {
		for _, a := range s.Areas {
			if a.holds(world, x, z) {
				return s.Name
			}
		}
	}
	if voxKeep.holds(world, x, z) {
		return RaidZoneVox
	}
	return ""
}

// RaidStageCreature reports a name a raid stage lists, in any case: a boss, or a creature of
// its fight (a listed name may end in % for any ending).
func RaidStageCreature(name string) bool {
	k := NPCClassKey(name)
	for _, s := range RaidStages {
		for _, list := range [][]string{s.Creatures, s.Anywhere} {
			for _, c := range list {
				c = strings.ToLower(c)
				if p, any := strings.CutSuffix(c, "%"); k == c || any && strings.HasPrefix(k, p) {
					return true
				}
			}
		}
	}
	return false
}
