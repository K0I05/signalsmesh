// Package packs holds starter templates: ready-made device types, flows,
// alarm rules and dashboards for common jobs. Each pack is a bundle that
// works on any workspace whose devices carry the pack's kind label.
package packs

import (
	"embed"
	"errors"
)

//go:embed *.yaml
var files embed.FS

// Pack describes one starter template.
type Pack struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Label       string `json:"label"` // the label devices need, like kind=environment
}

// All lists the packs.
var All = []Pack{
	{Name: "environment-monitoring", Title: "Environment monitoring",
		Description: "Temperature, humidity, CO2 and battery for rooms and buildings: hourly averages, comfort and air quality alarms, and a dashboard.",
		Label:       "kind=environment"},
	{Name: "weather-station", Title: "Weather station",
		Description: "Wind speed and direction (m/s, degrees), temperature, humidity and pressure: 2-minute, 10-minute and hourly wind statistics, a gale alarm, and a dashboard.",
		Label:       "kind=weather-station"},
	{Name: "air-quality", Title: "Air quality",
		Description: "Outdoor particles, ozone, nitrogen dioxide, sulphur dioxide and carbon monoxide: hourly averages, the Air Quality Health Index of Canada and the US Air Quality Index with their alarms, checks that mark suspect and bad readings, and a dashboard with a map. Stations with the label country=us raise the alarms of the US index.",
		Label:       "kind=air-quality"},
	{Name: "water-quality", Title: "Water quality",
		Description: "Rivers and lakes: oxygen saturation, salinity, free ammonia and the CCME Water Quality Index, alarms at Canadian guidelines for life in fresh water, checks that mark suspect and bad readings, and a dashboard with a map.",
		Label:       "kind=water-quality"},
	{Name: "met-ocean", Title: "Met-ocean",
		Description: "Buoys, harbours and tide gauges: sea state, wave steepness, storm surge, ice from spray, 10-minute wind and current and falling pressure, with alarms, checks that mark suspect and bad readings, and a dashboard with a map.",
		Label:       "kind=met-ocean"},
	{Name: "road-weather", Title: "Road weather",
		Description: "Roadside weather stations (NTCIP 1204): ice, freezing, visibility, gust and fault alarms, road surface temperatures, checks that mark suspect and bad readings, and a dashboard with a map.",
		Label:       "kind=road-weather"},
	{Name: "weather-radar", Title: "Weather radar",
		Description: "Warnings up to an hour before rain, snow or freezing rain reaches a road, from the public weather radar of North America. Switch it on in the tab Radar of each stretch of road (an asset with a line) or weather station.",
		Label:       "kind=road-segment or kind=road-weather"},
	{Name: "fields-frost", Title: "Fields and frost",
		Description: "Alarms for fields, orchards and berries before frost harms them, by crop and growth stage, a dashboard with the fields on a map, and a device type for a weather station on a farm. Add the fields on the page Fields first; the server works out tonight's frost by itself.",
		Label:       "kind=field and kind=field-station"},
	{Name: "flood-warning", Title: "Flood warning",
		Description: "Streams, culverts and underpasses beside a road: alarms before the water reaches the road, when it does and when a sensor falls silent, a system that proposes messages for signs and flashes beacons, device types and a dashboard. Add the places on the page Floods first; the server works out when the water gets to the road.",
		Label:       "kind=flood-point and kind=water-level, and the same site label for the signs"},
	{Name: "parking", Title: "Parking",
		Description: "Streets and parking lots: alarms when a place is full, when cars stay longer than they may and when sensors fall silent, a system that proposes messages for signs, device types and a dashboard. Add the places on the page Parking first; the server works out how full they are and how full they usually are.",
		Label:       "kind=parking, and the same guide label for the signs"},
	{Name: "waste-bins", Title: "Waste bins",
		Description: "Bins with a sensor for how full they are: alarms when bins are full to the brim, when sensors fall silent and when a bin gets hot, a device type and a dashboard. Add the areas on the page Waste bins first; the server works out when each bin will be full and which ones a round should empty.",
		Label:       "kind=waste-bin for the bins and kind=waste-area for the areas"},
	{Name: "irrigation", Title: "Irrigation",
		Description: "Alarms for fields that need water tonight, that are too dry already, and for watering that went wrong, a dashboard, and device types for valves, water meters and soil probes. Set up the water of each field on the page Fields first; the server counts what is left in the soil by itself, and only waters when a person ordered it.",
		Label:       "kind=field, kind=irrigation-valve, kind=irrigation-meter and kind=soil-probe"},
	{Name: "weather-alert-signs", Title: "Weather alert signs",
		Description: "Proposes a message for the signs of a road while an official weather alert for ice, snow, fog, wind or flooding touches it. An operator approves it first. Choose the source and areas of the alerts on the page Weather alerts.",
		Label:       "kind=road-segment and kind=message-sign, with the same site label"},
	{Name: "highway-corridor", Title: "Highway corridor",
		Description: "Signs, flashing beacons, detectors, weather stations, signals and cameras of one road that work together: proposes advisories and warnings for ice, fog and gusts and a timing plan for queues, which an operator approves or lets go out by themselves and can take down, with traffic alarms, and a dashboard whose map colours each road segment by its worst level. Give the devices of a road the same corridor label, and kinds message-sign, beacon, vehicle-detector, road-weather, traffic-signal, camera and traffic-warning (the edge node's rules).",
		Label:       "corridor=my-road"},
	{Name: "roadside-equipment", Title: "Roadside equipment types",
		Description: "Device types, with streams and units, for what the edge node reads beside a road: message signs, vehicle detectors, traffic counters, ramp meters, street lighting, roadside units, signals and their field masters, beacons and cameras. Nothing else: no alarms and no dashboard. Then open Device types and give each type to its devices.",
		Label:       "kind=message-sign and others"},
	{Name: "high-wind-warning", Title: "High wind warning",
		Description: "Follows the edge node's wind warnings, which show the strongest gust of a few weather stations on signs and flash beacons from a limit on: alarms for high wind, missing stations, signs and beacons that fail and an edge node that went silent, and a dashboard. Label the rule's device kind=wind-warning, its signs gust-sign and its beacons wind-beacon.",
		Label:       "kind=wind-warning"},
	{Name: "road-condition-warning", Title: "Road condition warning",
		Description: "A system that watches the road surface and the visibility at one site and warns drivers ahead of it: a template with message signs, a road weather station, a present weather and visibility sensor and cameras, five levels from “Road may freeze” to “Ice and very low visibility”, and words of its own for signs far ahead and near. Everything in it can be changed in the app, and it asks a person first until you set it to automatic. Give the equipment of a site the same site label, and signs sign=ahead or sign=near.",
		Label:       "site=my-site"},
	{Name: "energy-metering", Title: "Energy metering",
		Description: "kWh counters, power and voltage: energy per hour and day, peak power, voltage alarms (230 V ±10%, or 114 to 126 V for meters that are labelled grid=north-america too), and a dashboard.",
		Label:       "kind=energy-meter"},
	{Name: "municipal-building", Title: "Municipal building",
		Description: "Town halls, arenas, libraries and other buildings with opening hours: an alarm when ventilation, heating or lights run although the building is closed, device types, and a dashboard. Set up each building on the page Buildings first. Its meters go with the pack Energy metering.",
		Label:       "kind=building"},
	{Name: "hvac-faults", Title: "Heating and ventilation faults",
		Description: "Finds what wastes energy or wears out equipment without anyone noticing: heating and cooling at the same time, cooling although the air outside is cold enough, supply air off its setpoint, a sensor or a damper that can't be right, a fan that doesn't follow, a boiler that starts too often, and rooms that don't reach their setpoint. The air handler rules follow those that NIST published.",
		Label:       "kind=air-handler, kind=boiler, kind=thermostat"},
	{Name: "ice-arena", Title: "Ice arena",
		Description: "The refrigeration of an ice rink: alarms for a brine pump or chiller that stops, ice that gets too warm, power that is out and equipment that went silent, device types, and a dashboard. Say on the page Relationships what feeds what, and the alarm of the pump names the ice and the event that it puts at risk. Label brine pumps and chillers plant=refrigeration too.",
		Label:       "kind=brine-pump, kind=chiller, kind=ice-sensor and kind=switchboard"},
	{Name: "livestock-barn", Title: "Livestock barn",
		Description: "Barns for dairy cattle, pigs and poultry: heat stress index and its levels, ammonia, carbon dioxide, fans that should run but do not, power, and water use against the days before, with alarms, device types and a dashboard. The alarms that wake people use the call list Barn. Label climate sensors animals=dairy, animals=pigs or animals=poultry too.",
		Label:       "kind=barn-climate, kind=barn-fan, kind=barn-power and kind=barn-water"},
	{Name: "cold-chain", Title: "Cold chain",
		Description: "Fridge and freezer probes with door contacts: temperature excursion and door alarms, door-open time, and a dashboard. Label freezers storage=freezer too, so they get their own alarm above -15 °C and the Frozen alarm skips them.",
		Label:       "kind=cold-storage"},
}

// ErrUnknown means no pack has that name.
var ErrUnknown = errors.New("no starter pack with that name")

// Bundle returns a pack's bundle YAML.
func Bundle(name string) ([]byte, error) {
	for _, p := range All {
		if p.Name == name {
			return files.ReadFile(name + ".yaml")
		}
	}
	return nil, ErrUnknown
}
