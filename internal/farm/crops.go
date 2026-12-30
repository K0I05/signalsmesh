package farm

import "math"

// Stage is a time in a crop's year with the frost that it stands. Limits are
// air temperatures in °C at the plant that harm after about half an hour.
type Stage struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Some *float64 `json:"some,omitempty"` // from here on about a tenth of the buds or blossoms is lost
	Most *float64 `json:"most,omitempty"` // here about nine tenths are
}

// Crop is one that something is known about: the frost that it stands, how it
// uses water, or both.
type Crop struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Group  string  `json:"group"`
	Stages []Stage `json:"stages"` // from winter to harvest; those without limits need no watch
	Note   string  `json:"note,omitempty"`
	Source string  `json:"source"`
	URL    string  `json:"url"`
	// What is usual for its degree days.
	Method string   `json:"method"`
	Base   float64  `json:"base"`
	Cap    *float64 `json:"cap,omitempty"`
	// Water is how it uses water, if that is known.
	Water *CropWater `json:"water,omitempty"`
}

// Stage returns one of a crop.
func (c Crop) Stage(id string) (Stage, bool) {
	for _, s := range c.Stages {
		if s.ID == id {
			return s, true
		}
	}
	return Stage{}, false
}

// CropOf returns the crop with an id.
func CropOf(id string) (Crop, bool) {
	for _, c := range Crops {
		if c.ID == id {
			return c, true
		}
	}
	return Crop{}, false
}

const none = -999

// f turns the °F of the sources into °C, to a tenth.
func f(v float64) *float64 {
	if v == none {
		return nil
	}
	c := math.Round((v-32)*50/9) / 10
	return &c
}

func at(id, name string, some, most float64) Stage {
	return Stage{ID: id, Name: name, Some: f(some), Most: f(most)}
}

const (
	msu    = "Michigan State University Extension, after Washington State University EB0913"
	msuURL = "https://www.canr.msu.edu/news/critical_spring_temperatures_for_tree_fruit_bud_stages"
	psu    = "Penn State Extension"
	psuURL = "https://extension.psu.edu/frost-and-freeze-damage-on-berry-crops"
	fruit  = "Buds of a warm week stand less than those of a cold one, by 2 °C or more."
)

func tree(id, name string, stages ...Stage) Crop {
	all := append([]Stage{at("dormant", "Dormant", none, none)}, stages...)
	return Crop{ID: id, Name: name, Group: "Orchard", Stages: append(all, at("after", "Fruit set to harvest", none, none)), Note: fruit, Source: msu, URL: msuURL, Method: Average, Base: 5}
}

// thirsty is a crop that no frost limits are known for here, only its water.
func thirsty(id, name, group string, base float64) Crop {
	return Crop{ID: id, Name: name, Group: group, Stages: []Stage{}, Note: "No published frost limits are known here for this crop. Set your own to watch it for frost.", Source: fao, URL: faoURL, Method: Average, Base: base}
}

const (
	fao    = "FAO Irrigation and Drainage Paper 56"
	faoURL = "https://www.fao.org/4/x0490e/x0490e00.htm"
)

// Crops are those with published frost limits or water needs.
var Crops = []Crop{
	tree("apple", "Apple", at("silver-tip", "Silver tip", 15, 2), at("green-tip", "Green tip", 18, 10), at("half-inch-green", "Half-inch green", 23, 15),
		at("tight-cluster", "Tight cluster", 27, 21), at("first-pink", "First pink", 28, 24), at("full-pink", "Full pink", 28, 25),
		at("first-bloom", "First bloom", 28, 25), at("full-bloom", "Full bloom", 28, 25), at("post-bloom", "Post bloom", 28, 25)),
	tree("pear", "Pear", at("bud-swell", "Bud swell", 15, 0), at("bud-burst", "Bud burst", 20, 6), at("tight-cluster", "Tight cluster", 24, 15),
		at("first-white", "First white", 25, 19), at("full-white", "Full white", 26, 22), at("first-bloom", "First bloom", 27, 23),
		at("full-bloom", "Full bloom", 28, 24), at("post-bloom", "Post bloom", 28, 24)),
	tree("peach", "Peach", at("bud-swell", "Bud swell", 18, 1), at("calyx-green", "Calyx green", 21, 5), at("calyx-red", "Calyx red", 23, 9),
		at("first-pink", "First pink", 25, 15), at("first-bloom", "First bloom", 26, 21), at("full-bloom", "Full bloom", 27, 24), at("post-bloom", "Post bloom", 28, 25)),
	tree("sweet-cherry", "Sweet cherry", at("bud-swell", "Bud swell", 17, 5), at("side-green", "Side green", 22, 9), at("green-tip", "Green tip", 25, 14),
		at("tight-cluster", "Tight cluster", 26, 17), at("open-cluster", "Open cluster", 27, 21), at("first-white", "First white", 27, 24),
		at("first-bloom", "First bloom", 28, 25), at("full-bloom", "Full bloom", 28, 25), at("post-bloom", "Post bloom", 28, 25)),
	tree("tart-cherry", "Tart cherry", at("bud-swell", "Bud swell", 15, 0), at("side-green", "Side green", 24, 10), at("green-tip", "Green tip", 26, 22),
		at("tight-cluster", "Tight cluster", 26, 24), at("open-cluster", "Open cluster", 28, 24), at("first-white", "First white", 28, 24),
		at("first-bloom", "First bloom", 28, 24), at("full-bloom", "Full bloom", 28, 24)),
	tree("plum", "European plum", at("bud-swell", "Bud swell", 14, 0), at("side-white", "Side white", 17, 3), at("tip-green", "Tip green", 20, 7),
		at("tight-cluster", "Tight cluster", 24, 16), at("first-white", "First white", 26, 22), at("first-bloom", "First bloom", 27, 23),
		at("full-bloom", "Full bloom", 28, 23), at("post-bloom", "Post bloom", 28, 23)),
	tree("apricot", "Apricot", at("bud-swell", "Bud swell", 15, none), at("bud-burst", "Bud burst", 20, 0), at("red-tip", "Red tip", 22, 9),
		at("first-white", "First white", 24, 14), at("first-bloom", "First bloom", 25, 19), at("full-bloom", "Full bloom", 27, 22),
		at("in-the-shuck", "In the shuck", 27, 24), at("green-fruit", "Green fruit", 28, 25)),

	{ID: "wild-blueberry", Name: "Wild blueberry", Group: "Berries", Method: Average, Base: 0,
		Stages: []Stage{at("dormant", "Dormant", none, none), at("closed", "Flowers visible, still closed", 28, none), at("bloom", "Open flowers", 30.5, 26), at("after", "Fruit set to harvest", none, none)},
		Note:   "Two hours at -2.2 °C cost about half of the open flowers, and at -3.3 °C about three quarters.",
		Source: "University of Maine Cooperative Extension, after research in Nova Scotia", URL: "https://extension.umaine.edu/blueberries/?p=25430"},
	{ID: "highbush-blueberry", Name: "Highbush blueberry", Group: "Berries", Method: Average, Base: 7,
		Stages: []Stage{at("dormant", "Dormant", none, none), at("bud-swell", "Bud swell", 20, none), at("tight", "Clusters still tight", 23, none), at("separated", "Buds in the cluster separated", 25, none),
			at("closed", "Flowers full size, closed", 26, none), at("bloom", "Open flowers", 27, none), at("petal-fall", "Just after petal fall", 28, none), at("after", "Berries growing", none, none)},
		Note: "Of a range of limits, this is the upper, careful end.", Source: psu, URL: psuURL},
	{ID: "strawberry", Name: "Strawberry", Group: "Berries", Method: Average, Base: 0,
		Stages: []Stage{at("dormant", "Dormant", none, none), at("crown", "Buds just out of the crown", 10, none), at("tight", "Tight buds", 22, none), at("popcorn", "Popcorn (white showing)", 28, none),
			at("bloom", "Open blossoms", 30, none), at("fruit", "Green fruit", 28, none), at("after", "Harvested", none, none)},
		Note: "Flowers close to the ground are colder than the air of a station, often by a degree or two.", Source: psu + " and the Ontario ministry of agriculture (popcorn)", URL: psuURL},
	{ID: "grape", Name: "Grape", Group: "Berries", Method: Average, Base: 10,
		Stages: []Stage{at("dormant", "Dormant", none, none), at("bud-burst", "Bud burst", 30, 28), at("first-leaf", "First flat leaf", 31, 28.4), at("second-leaf", "Second flat leaf", 31, 28.9), at("after", "Later", none, none)},
		Note:   "The lower limit is where half of the shoots of Pinot noir die. The upper one is our careful choice below 0 °C.", Source: "NC State Extension, after Gardea (1987) and Sugar (2003)",
		URL: "https://strawberries.ces.ncsu.edu/wp-content/uploads/2017/01/cold-protection-in-winegrapes.pdf"},

	{ID: "corn", Name: "Corn", Group: "Field crops", Method: Limited, Base: 10, Cap: f(86),
		Stages: []Stage{at("sown", "Sown, not up yet", none, none), at("young", "Up, less than 6 leaves", 28, none), at("tall", "6 leaves to ripening", 32, 28), at("ripe", "Ripe (black layer)", none, none)},
		Note:   "Until 6 leaves the growing point is below the ground, and plants often come back.", Source: "South Dakota State and North Dakota State Extension", URL: "https://extension.sdstate.edu/late-spring-frost-damage-corn-and-soybeans"},
	{ID: "soybean", Name: "Soybean", Group: "Field crops", Method: Limited, Base: 10, Cap: f(86),
		Stages: []Stage{at("sown", "Sown, not up yet", none, none), at("growing", "Up, until the pods turn yellow", 32, 28), at("ripe", "Yellow pods or later", none, none)},
		Source: "North Dakota State Extension", URL: "https://www.ndsu.edu/agriculture/ag-hub/ag-topics/crop-production/crops/corn/fall-frost-damage-field-crops"},
	{ID: "dry-bean", Name: "Dry bean", Group: "Field crops", Method: Limited, Base: 10, Cap: f(86),
		Stages: []Stage{at("sown", "Sown, not up yet", none, none), at("growing", "Up, until the pods ripen", 32, 30), at("ripe", "Ripe", none, none)},
		Source: "North Dakota State Extension", URL: "https://www.ndsu.edu/agriculture/ag-hub/ag-topics/crop-production/crops/corn/fall-frost-damage-field-crops"},
	{ID: "wheat", Name: "Wheat and other small grains", Group: "Field crops", Method: Average, Base: 0,
		Stages: []Stage{at("early", "Before late boot", none, none), at("flowering", "Late boot to milk", 32, none), at("dough", "Past mid-dough", 25, none), at("ripe", "Ripe", none, none)},
		Source: "North Dakota State Extension", URL: "https://www.ndsu.edu/agriculture/ag-hub/ag-topics/crop-production/crops/corn/fall-frost-damage-field-crops"},
	thirsty("alfalfa", "Alfalfa for hay", "Field crops", 5),
	thirsty("pasture", "Pasture, grazed in rotation", "Field crops", 5),
	thirsty("potato", "Potato", "Vegetables", 5),
	thirsty("tomato", "Tomato", "Vegetables", 10),
	thirsty("onion", "Onion", "Vegetables", 5),
	thirsty("carrot", "Carrot", "Vegetables", 5),
	thirsty("cabbage", "Cabbage, broccoli and the like", "Vegetables", 5),
	thirsty("lettuce", "Lettuce", "Vegetables", 5),
}

// The water needs of FAO-56: tables 11, 12 and 22. Those of trees are without
// a green cover between the rows, and after a winter with hard frost. Where
// table 11 has no days for a crop, they are a start of our own.
var needs = map[string]CropWater{
	"apple": trees(0.45, 0.95, 0.70), "pear": trees(0.45, 0.95, 0.70), "sweet-cherry": trees(0.45, 0.95, 0.70), "tart-cherry": trees(0.45, 0.95, 0.70),
	"peach": trees(0.45, 0.90, 0.65), "plum": trees(0.45, 0.90, 0.65), "apricot": trees(0.45, 0.90, 0.65),
	"wild-blueberry":     {Kc: [3]float64{0.30, 1.05, 0.50}, Root: 0.6, Share: 0.50, Days: [4]int{20, 50, 70, 30}, Lives: true, Own: true},
	"highbush-blueberry": {Kc: [3]float64{0.30, 1.05, 0.50}, Root: 0.6, Share: 0.50, Days: [4]int{20, 50, 70, 30}, Lives: true, Own: true},
	"strawberry":         {Kc: [3]float64{0.40, 0.85, 0.75}, Root: 0.2, Share: 0.20, Days: [4]int{20, 30, 70, 30}, Lives: true, Own: true},
	"grape":              {Kc: [3]float64{0.30, 0.70, 0.45}, Root: 1.0, Share: 0.45, Days: [4]int{20, 50, 90, 20}, Lives: true},
	"corn":               {Kc: [3]float64{0.30, 1.20, 0.60}, Root: 1.0, Share: 0.55, Days: [4]int{30, 40, 50, 50}},
	"soybean":            {Kc: [3]float64{0.40, 1.15, 0.50}, Root: 0.6, Share: 0.50, Days: [4]int{20, 30, 60, 25}},
	"dry-bean":           {Kc: [3]float64{0.40, 1.15, 0.35}, Root: 0.6, Share: 0.45, Days: [4]int{20, 30, 40, 20}},
	"wheat":              {Kc: [3]float64{0.30, 1.15, 0.30}, Root: 1.0, Share: 0.55, Days: [4]int{20, 25, 60, 30}},
	"alfalfa":            {Kc: [3]float64{0.40, 0.95, 0.90}, Root: 1.0, Share: 0.55, Days: [4]int{10, 30, 100, 10}, Lives: true, Own: true},
	"pasture":            {Kc: [3]float64{0.40, 0.95, 0.85}, Root: 0.5, Share: 0.60, Days: [4]int{10, 20, 120, 20}, Lives: true, Own: true},
	"potato":             {Kc: [3]float64{0.50, 1.15, 0.75}, Root: 0.4, Share: 0.35, Days: [4]int{25, 30, 45, 30}},
	"tomato":             {Kc: [3]float64{0.60, 1.15, 0.80}, Root: 0.7, Share: 0.40, Days: [4]int{35, 40, 50, 30}},
	"onion":              {Kc: [3]float64{0.70, 1.05, 0.75}, Root: 0.3, Share: 0.30, Days: [4]int{15, 25, 70, 40}},
	"carrot":             {Kc: [3]float64{0.70, 1.05, 0.95}, Root: 0.5, Share: 0.35, Days: [4]int{30, 40, 60, 20}},
	"cabbage":            {Kc: [3]float64{0.70, 1.05, 0.95}, Root: 0.5, Share: 0.45, Days: [4]int{40, 60, 50, 15}},
	"lettuce":            {Kc: [3]float64{0.70, 1.00, 0.95}, Root: 0.3, Share: 0.30, Days: [4]int{20, 30, 15, 10}},
}

func trees(young, full, end float64) CropWater {
	return CropWater{Kc: [3]float64{young, full, end}, Root: 1.0, Share: 0.50, Days: [4]int{20, 70, 90, 30}, Lives: true}
}

func init() {
	for i := range Crops {
		if n, ok := needs[Crops[i].ID]; ok {
			Crops[i].Water = &n
		}
	}
}

// Other is a crop without limits that we know: the grower sets them.
const Other = "other"
