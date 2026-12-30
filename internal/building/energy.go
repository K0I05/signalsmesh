package building

import "slices"

// Fuel is a kind of energy that a building buys.
type Fuel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Units []Unit `json:"units"` // the first is how it is usually sold
	// Carbon is what burning it gives off, kg of CO₂ equivalent for each kWh.
	// That of electricity depends on the region.
	Carbon float64 `json:"carbon,omitempty"`
}

// Unit is one that meters and bills use.
type Unit struct {
	ID  string  `json:"id"`
	KWh float64 `json:"kwh"` // in one of it
}

const gj = 1000 / 3.6 // kWh

// Heat in fuels is the higher heating value from Statistics Canada, Report on
// Energy Supply and Demand 2008: gas 38.26 MJ/m³, light fuel oil 38.80 MJ/L,
// propane 25.31 MJ/L.
const (
	gasKWh     = 38.26 / 3.6
	oilKWh     = 38.80 / 3.6
	propaneKWh = 25.31 / 3.6
)

// co2e adds methane and nitrous oxide, in g, to carbon dioxide in g, and
// returns kg. A tonne of them counts as 28 and 265 tonnes (IPCC, fifth
// assessment, 100 years).
func co2e(co2, ch4, n2o float64) float64 { return (co2 + 28*ch4 + 265*n2o) / 1000 }

// Fuels lists them. The carbon is from Environment and Climate Change Canada,
// Emission factors and reference values, version 4.0, September 2026, for
// natural gas that of Nova Scotia and New Brunswick (Quebec has 0.4 % more).
var Fuels = []Fuel{
	{ID: "electricity", Name: "Electricity", Units: []Unit{{"kWh", 1}, {"MWh", 1000}, {"Wh", 0.001}, {"GJ", gj}}},
	{ID: "gas", Name: "Natural gas", Units: []Unit{{"m³", gasKWh}, {"GJ", gj}, {"kWh", 1}, {"ft³", gasKWh * 0.0283168}, {"therm", 29.3001}}, Carbon: co2e(1919, 0.037, 0.033) / gasKWh},
	{ID: "oil", Name: "Heating oil", Units: []Unit{{"L", oilKWh}, {"US gal", oilKWh * 3.785412}, {"kWh", 1}, {"GJ", gj}}, Carbon: co2e(2753, 0.026, 0.031) / oilKWh},
	{ID: "propane", Name: "Propane", Units: []Unit{{"L", propaneKWh}, {"US gal", propaneKWh * 3.785412}, {"kWh", 1}, {"GJ", gj}}, Carbon: co2e(1515, 0.024, 0.108) / propaneKWh},
	{ID: "heat", Name: "Heat from a district network", Units: []Unit{{"kWh", 1}, {"MWh", 1000}, {"GJ", gj}}},
}

// Region is where a building stands, for its electricity and its holidays.
type Region struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Carbon   float64  `json:"carbon"` // of electricity, kg CO₂e/kWh used; 0 is not known
	Holidays []string `json:"holidays"`
}

// Regions lists them. The carbon of electricity is the consumption intensity
// for 2026 of the same source as for fuels. The holidays are the paid ones for
// most workers there; public buildings often keep more.
var Regions = []Region{
	{"CA-NS", "Nova Scotia", 0.581, []string{"new-year", "february", "good-friday", "canada", "labour", "remembrance", "christmas"}},
	{"CA-NB", "New Brunswick", 0.234, []string{"new-year", "february", "good-friday", "canada", "august", "labour", "remembrance", "christmas"}},
	{"CA-PE", "Prince Edward Island", 0.234, []string{"new-year", "february", "good-friday", "canada", "labour", "reconciliation", "remembrance", "christmas"}},
	{"CA-NL", "Newfoundland and Labrador", 0.017, []string{"new-year", "good-friday", "canada", "labour", "remembrance", "christmas"}},
	{"CA-QC", "Quebec", 0.0019, []string{"new-year", "good-friday", "victoria", "saint-jean", "canada", "labour", "thanksgiving", "christmas"}},
	{"CA-ON", "Ontario", 0.059, []string{"new-year", "february", "good-friday", "victoria", "canada", "labour", "thanksgiving", "christmas", "boxing"}},
	{"CA-MB", "Manitoba", 0.0025, nil},
	{"CA-SK", "Saskatchewan", 0.631, nil},
	{"CA-AB", "Alberta", 0.438, nil},
	{"CA-BC", "British Columbia", 0.018, nil},
	{"CA-YT", "Yukon", 0.074, nil},
	{"CA-NT", "Northwest Territories", 0.420, nil},
	{"CA-NU", "Nunavut", 0.800, nil},
	{"US", "United States", 0, []string{"new-year", "mlk", "february", "memorial", "juneteenth", "independence", "labour", "columbus", "remembrance", "thanksgiving-us", "christmas"}},
	{"", "Elsewhere", 0, nil},
}

func fuel(id string) (Fuel, bool) {
	i := slices.IndexFunc(Fuels, func(f Fuel) bool { return f.ID == id })
	if i < 0 {
		return Fuel{}, false
	}
	return Fuels[i], true
}

func (f Fuel) unit(id string) (Unit, bool) {
	i := slices.IndexFunc(f.Units, func(u Unit) bool { return u.ID == id })
	if i < 0 {
		return Unit{}, false
	}
	return f.Units[i], true
}

// Rate is what a kWh of a fuel costs and gives off. nil is not known.
type Rate struct {
	Cost   *float64 `json:"cost,omitempty"`
	Carbon *float64 `json:"carbon,omitempty"` // kg CO₂e
}

// Rate returns that of a fuel for this building.
func (s Setup) Rate(id string) Rate {
	var r Rate
	f, ok := fuel(id)
	if !ok {
		return r
	}
	t := s.Tariffs[id]
	if u, ok := f.unit(t.Unit); ok && t.Price != nil {
		c := *t.Price / u.KWh
		r.Cost = &c
	}
	carbon := f.Carbon
	if id == "electricity" {
		if i := slices.IndexFunc(Regions, func(x Region) bool { return x.ID == s.Region }); i >= 0 {
			carbon = Regions[i].Carbon
		}
	}
	if t.Carbon != nil {
		r.Carbon = t.Carbon
	} else if carbon > 0 {
		r.Carbon = &carbon
	}
	return r
}
