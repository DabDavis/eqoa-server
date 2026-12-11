// Command icetombart appends the removable ramp cover to the relic-enabled
// dungeon-art.csf made by tools/art/icetomb/build.py.
package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/eqoa/server/internal/worlds"
)

func main() {
	iso := flag.String("iso", "", "operator's Frontiers (USA) disc image")
	base := flag.String("base", "", "reviewed relic-enabled dungeon-art.csf")
	out := flag.String("out", "", "destination for the updated dungeon-art.csf")
	flag.Parse()
	if *iso == "" || *base == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	b, err := os.ReadFile(*base)
	if err != nil {
		log.Fatal(err)
	}
	disc, err := worlds.OpenDisc(*iso)
	if err != nil {
		log.Fatal(err)
	}
	defer disc.Close()
	var resident []worlds.Resident
	for _, name := range []string{"CHAR.ESF", "ITEM.ESF", "ARIAL.CSF", "UI.CSF", "ARIALUI.CSF", "ITEMICON.ESF", "SPELLFX.CSF", "FX.CSF", "ADDART.CSF"} {
		file, err := worlds.OpenResident(disc, name)
		if err != nil {
			log.Fatal(err)
		}
		resident = append(resident, file)
	}
	ramp, err := worlds.AppendIcetombRampArt(disc, b, resident)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, ramp, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d bytes, SHA-256 %x\n", *out, len(ramp), sha256.Sum256(ramp))
}
