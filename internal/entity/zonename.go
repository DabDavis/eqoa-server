package entity

// ZoneName is the game's own name of the zone a place is in: CLIENT's ZoneName
// (vientity.cpp), a grid of zoneSquare units a square for each world, as the
// client's search window and its map name it. A sea or an edge square, and a
// world without a grid, is no place to be told of (false).
func ZoneName(world uint8, x, z float32) (string, bool) {
	grid := zoneNames[world]
	row, col := int(z/zoneSquare)-1, int(x/zoneSquare)-1
	if x < 0 || z < 0 || row < 0 || row >= len(grid) || col < 0 || col >= len(grid[row]) || grid[row][col] == "" {
		return "", false
	}
	return grid[row][col], true
}

const zoneSquare = 2000

// zoneNames is the grids: by world, the square south, then the square east, the
// first of each at 2,000.
var zoneNames = map[uint8][][]string{
	0: {
		{"", "", "", "", "", "", "", "", "", "", "W Dread Sea", "Isle of Dread", "E Dread Sea"},
		{"", "Permafrost", "Snowblind Plains", "Anu Village", "Frosteye Valley", "Halas", "Snowfist", "Greyvax's Caves", "Fayspire Gate", "", "SW Dread Sea", "S Dread Sea", "SE Dread Sea"},
		{"", "Zentar's Keep", "Unkempt North", "North Wilderlands", "Guardian Forest", "Freezeblood Village", "Goldfeather Eyrie", "Snafitzer's House", "Fayspires, Tethelin", "Kara Village", "Klick'Anon", "Rogue Clockworks"},
		{"", "Bogman Village", "Unkempt Glade", "Salisearaneen", "Gramash Ruins", "Diren Village", "Moradhim", "Shon-To Monastery", "Thedruk", "Castle Felstar", "Collonridge Cemetary", "Neriak, Nektulos"},
		{"", "Mariel Village", "Twisted Tower", "Murnf", "Spirit Talker's Wood", "Mt. Hatespike", "Baga Village", "Misty Thicket", "Rivervale", "North Kithicor", "The Green Rift", "Bobble-by-Water"},
		{"", "Wyndhaven", "Jethro's Cast", "Surefall Glade", "Wymondham", "Blackburrow", "Merry-by-Water", "Runnyeye", "Moss Mouth Cavern", "Saerk Towers", "Mu Lin's Reach", "Hodstock and Temby"},
		{"", "Whale Hill", "Crethley Manor", "Fog Marsh", "Al Karad Ruins", "Jared's Blight", "Bandit Hills", "Highpass Hold", "Bastable Village", "Tomb of Kings", "Temple of Light", "Freeport"},
		{"", "Qeynos", "Hagley", "Bear Cave", "Blakedown", "Alseop's Wall", "Strag's Rest", "Trail's End", "Ferran's Hope", "Deathfist Forge", "Northwestern Ro", "Northern Ro"},
		{"", "Qeynos Prison", "Druid's Watch", "Spider Mine", "Mayfly Glade", "Forkwatch", "Salt Mine", "Dshinn's Redoubt", "Desert Hate", "Deathfist Citadel", "Muniel's Tea Garden"},
		{"", "Highbourne", "Stoneclaw", "Aviak Village", "Urglunt's Wall", "South Crossroads", "Centaur Valley", "Wktaan's 4th Talon", "Deathfist Horde", "Box Canyons", "Al Farak Ruins"},
		{"", "", "", "", "", "Widow's Peak", "Brog Fens", "Serpent Hills", "Chiktar Hive", "Eternal Desert", "Sycamore Joy's Rest"},
		{"", "", "", "", "", "Kelinar", "Fort Alliance", "Tak 'Xiz", "Tak 'Xiv", "Oasis", "Great Waste", "Elemental Towers"},
		{"", "", "", "", "", "Gerntar Mines", "Elephant Graveyard", "Tak 'Xiz South", "Takish'Hiz", "Sea of Lions", "Slithtar Hive", "Hazinak"},
		{"", "", "", "", "", "Oggok Gate", "Kerplunk Outpost", "Lake Noregard", "Burial Mounds", "Ant Colonies", "Sslathis", "Guk"},
		{"", "", "", "", "", "Mila's Reef", "Cazic-Thule", "Dinbak", "Stone Watchers", "Brokenskull Rock", "Basher's Enclave", "Grobb"},
	},
	1: {
		{"", "Geomancer's Citadel", "Cyclops Fortress", "Urglunt's Gate"},
		{"", "Geomancer's Pass", "Lake Rathe", "Sphinx Pyramid"},
		{"", "Dead Hills", "Ogre Ruins", "Oggok"},
		{"", "Envar", "West Feerrott", "Moggok's Gate"},
	},
	2: {
		{"", "Sylhilthis' Dwell", "West Plateau", "East Plateau", "Erud's Crossing"},
		{"", "West Toxxulia", "East Toxxulia", "Arcadin", "North Barren Coast"},
		{"", "Kerra Isle", "South Toxxulia", "Stonebrunt Mountains", "The Vastly Deep"},
		{"", "Abysmal Sea", "Paineel", "The Warrens", "South Barren Coast"},
		{"", "The Hunt", "Stone of Morthalis", "Gulf of Uzun", "Cape Dreg"},
	},
	3: {
		{},
		{"", "Solusek's Eye", "Lavastorm Mountains"},
	},
	4: {
		{},
		{"", "Plane of Sky"},
		{"", "Plane of Sky"},
	},
	5: {
		{"", "Last Home"},
		{},
		{"", "Zaoran Plateau"},
	},
}
