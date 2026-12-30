package engine

import (
	"testing"
	"time"
)

func TestHeatingFaultsPack(t *testing.T) {
	f := newFixture(t, "engine_hvac")
	f.pack("hvac-faults")
	air := func(name string) string { return f.device(name, map[string]string{"kind": "air-handler"}) }
	bad, dead, simple := air("bad"), air("dead"), air("simple")
	boiler, room := f.device("boiler", map[string]string{"kind": "boiler"}), f.device("room", map[string]string{"kind": "thermostat"})
	good := map[string]any{"running": 1.0, "wanted": 1.0, "heating_valve": 40.0, "cooling_valve": 0.0, "outside_air": 2.0, "return_air": 21.0, "mixed_air": 15.0, "supply_temperature": 18.4, "supply_setpoint": 18.0, "return_co2": 700.0}
	starts, perHour := 0.0, 4.0
	count := func(time.Time) map[string]any { starts += perHour / 12; return map[string]any{"starts": starts} }
	send := map[string]func(time.Time) map[string]any{bad: always(good), dead: always(good), simple: always(map[string]any{"running": 1.0, "power": 5.0}), boiler: count,
		room: always(map[string]any{"temperature": 20.0, "setpoint": 21.0, "co2": 900.0})}
	f.runFor(4*time.Hour, 5*time.Minute, send)
	for _, id := range []string{bad, dead, simple, boiler, room} {
		f.open(id)
	}
	f.near(boiler, "starts_1h", 4, 0.5)

	send[bad] = always(map[string]any{"running": 1.0, "wanted": 1.0, "heating_valve": 40.0, "cooling_valve": 20.0, "outside_air": 2.0, "return_air": 21.0, "mixed_air": -3.0, "supply_temperature": 14.0, "supply_setpoint": 18.0, "return_co2": 1150.0})
	send[simple] = always(map[string]any{"running": 1.0, "power": 5.0, "return_co2": 440.0})
	// A fan that stands still explains the rest.
	send[dead] = always(map[string]any{"running": 0.0, "wanted": 1.0, "heating_valve": 40.0, "cooling_valve": 20.0, "outside_air": 2.0, "return_air": 21.0, "mixed_air": -3.0, "supply_temperature": 14.0, "supply_setpoint": 18.0})
	send[room] = always(map[string]any{"temperature": 17.5, "setpoint": 21.0, "co2": 1300.0})
	perHour = 12
	f.runFor(3*time.Hour, 5*time.Minute, send)
	f.open(bad, "Heats and cools at the same time", "Cools although the air outside is cold enough", "Supply air is off its setpoint", "Air temperatures cannot be right", "Too little fresh air")
	f.open(dead, "Ventilation does not start")
	f.open(room, "Room does not get warm", "Room needs fresh air")
	f.open(boiler, "Boiler starts too often")
	f.open(simple, "Ventilates although hardly anybody is there")
}
