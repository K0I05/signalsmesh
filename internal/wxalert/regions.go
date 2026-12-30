package wxalert

// Region is a province, a territory, a state or the waters off them.
type Region struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
}

// seaCodes are the parts of the sea and the lakes as the US service numbers them.
var seaCodes = []string{"AM", "AN", "GM", "LC", "LE", "LH", "LM", "LO", "LS", "PH", "PK", "PM", "PS", "PZ", "SL"}

// USSea is the region of the waters off the United States.
const USSea = "US-SEA"

// Regions are all there are.
var Regions = func() []Region {
	var out []Region
	add := func(source, country string, list ...string) {
		for i := 0; i < len(list); i += 2 {
			out = append(out, Region{country + "-" + list[i], list[i+1], source})
		}
	}
	add(Canada, "CA", "AB", "Alberta", "BC", "British Columbia", "MB", "Manitoba", "NB", "New Brunswick", "NL", "Newfoundland and Labrador", "NS", "Nova Scotia",
		"NT", "Northwest Territories", "NU", "Nunavut", "ON", "Ontario", "PE", "Prince Edward Island", "QC", "Quebec", "SK", "Saskatchewan", "YT", "Yukon")
	add(US, "US", "AL", "Alabama", "AK", "Alaska", "AZ", "Arizona", "AR", "Arkansas", "CA", "California", "CO", "Colorado", "CT", "Connecticut", "DE", "Delaware",
		"DC", "District of Columbia", "FL", "Florida", "GA", "Georgia", "HI", "Hawaii", "ID", "Idaho", "IL", "Illinois", "IN", "Indiana", "IA", "Iowa", "KS", "Kansas",
		"KY", "Kentucky", "LA", "Louisiana", "ME", "Maine", "MD", "Maryland", "MA", "Massachusetts", "MI", "Michigan", "MN", "Minnesota", "MS", "Mississippi",
		"MO", "Missouri", "MT", "Montana", "NE", "Nebraska", "NV", "Nevada", "NH", "New Hampshire", "NJ", "New Jersey", "NM", "New Mexico", "NY", "New York",
		"NC", "North Carolina", "ND", "North Dakota", "OH", "Ohio", "OK", "Oklahoma", "OR", "Oregon", "PA", "Pennsylvania", "RI", "Rhode Island", "SC", "South Carolina",
		"SD", "South Dakota", "TN", "Tennessee", "TX", "Texas", "UT", "Utah", "VT", "Vermont", "VA", "Virginia", "WA", "Washington", "WV", "West Virginia",
		"WI", "Wisconsin", "WY", "Wyoming", "PR", "Puerto Rico", "VI", "US Virgin Islands", "GU", "Guam", "AS", "American Samoa", "MP", "Northern Mariana Islands",
		"SEA", "Coastal waters and the Great Lakes")
	return out
}()
