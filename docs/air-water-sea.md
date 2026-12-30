# Air, water and sea: from readings to a judgement

A monitor sends 38 µg/m³ of fine particles, a probe 5.4 mg/L of oxygen, a buoy waves of 4.5 m. Three starter packs turn such readings
into what people act on: a health risk, a warning that fish run short of oxygen, a very rough sea.

![Air quality of a town while smoke arrives](images/air-dashboard.png)

The places in these pictures are made up, and so are the readings.

## Set it up

1. Install a pack under **Packs**: **Air quality**, **Water quality** or **Met-ocean**.
2. Add each station under **Devices** with the pack's device type and its label: `kind=air-quality`, `kind=water-quality` or
   `kind=met-ocean`.
3. Give it a position, so that it is on the map.
4. Have it send its readings under the names below, in these units. It need not have all of them. Where a logger uses other names or
   units, turn them with a formula under **Calculations**.

| Pack | Streams |
| --- | --- |
| Air quality | `pm25`, `pm10` (µg/m³), `o3`, `no2`, `so2` (ppb), `co` (ppm), `temperature` (°C), `humidity` (%) |
| Water quality | `water_temperature` (°C), `ph`, `oxygen` (mg/L), `specific_conductance` (µS/cm at 25 °C), `turbidity` (NTU), `chlorophyll` (µg/L), `ammonia` and `nitrate` (mg/L as nitrogen, ammonia the total), `chloride` (mg/L), `water_level` (m), `flow` (m³/s), `pressure` (hPa, at the station) |
| Met-ocean | `wind_speed`, `wind_gust` (m/s), `wind_direction` (°), `temperature` (°C), `pressure` (hPa), `water_temperature` (°C), `wave_height` (significant, m), `wave_period` (peak, s), `wave_direction` (°), `current_speed` (m/s), `current_direction` (° it flows to), `water_level` and `water_level_predicted` (m, from the same zero) |

No station of your own yet? [Public stations](public-stations.md) come with the right names and units:

| Pack | Public stations |
| --- | --- |
| Air quality | The Air Quality Health Index of towns in Canada |
| Water quality | Rivers and lakes in the United States |
| Met-ocean | Buoys and coastal stations. For tide gauges, write `kind=met-ocean` under **More labels** when you add them, and you get the storm surge |

Each pack also checks the readings and marks suspect and bad ones, see [Data quality](data-quality.md).

## Air quality

| Result | |
| --- | --- |
| `aqhi`, `aqhi_risk.name` | Air Quality Health Index of Canada and its risk: low (shown as none), moderate from 4, high from 7, very high above 10 |
| `aqi`, `aqi_category.name`, `aqi_from` | US Air Quality Index, its category (good is shown as none), and the pollutant it comes from |
| `pm25_1h`, `o3_1h`, ... | Hourly averages, and `pm25_1d` per day |

- The Canadian index is the higher of two: ozone, nitrogen dioxide and fine particles over 3 hours, and fine particles of the last hour
  alone. British Columbia reports it like this because the second one follows smoke. Other provinces may do it otherwise.
- A sensor that measures only particles gets the second one. It says nothing about ozone, so on a hot day the real risk can be higher.
- Alarms go by the Canadian index from **high** on. Give stations in the United States the label `country=us`, and they go by the US
  index from **unhealthy** on.
- An index comes about 5 minutes after each full hour, and carries the time at which that hour began.

## Water quality

![Water of a river that loses its oxygen](images/water-dashboard.png)

| Result | |
| --- | --- |
| `oxygen_percent` | Oxygen in % of what water of this temperature, salinity and air pressure holds |
| `salinity` | From the conductivity, on the practical scale (PSS-78) |
| `ammonia_free` | Free ammonia (NH3), which harms fish: it rises with pH and temperature, at the same total |
| `water_index`, `water_index_rank` | Water Quality Index of the CCME, 0 to 100, excellent to poor |

- The alarms use guidelines of the Canadian Council of Ministers of the Environment for life in **fresh** water: oxygen from 6.5 mg/L
  (cold water, 9.5 where eggs and fry are), pH 6.5 to 9, free ammonia up to 0.019 mg/L. For the sea, or where a permit has other limits,
  change the rules under **Alarms**.
- The index compares the oxygen, pH, free ammonia, nitrate and chloride of the last 365 days with their guidelines, one value a day. It
  needs four of them on four days, and says little before all seasons are in it. The CCME made it for samples, so an index from a probe
  and one from samples of the same river differ. Change the parameters and limits in the calculation **Water Quality Index**.

## Met-ocean

![A storm reaches a buoy](images/sea-dashboard.png)

| Result | |
| --- | --- |
| `sea_state`, `sea_state_name` | Sea state of the WMO, 0 to 9 |
| `wave_steepness` | Height over length in deep water. Short steep waves are harder on small vessels than long ones of the same height |
| `surge` | How far the water stands above the predicted tide. The station or a feed has to send the prediction |
| `icing` | Ice from spray on vessels of 20 to 75 m: light above 0, moderate from 22.4, heavy from 53.3, extreme from 83 |
| `pressure_change_3h` | A fall of 6 hPa and more warns of a storm. The pressure should come at most every 10 seconds |
| `wind_10m` | Average wind of the last 10 minutes, and the highest value in them (`.max`) |
| `current_10m` | Average current of 10 minutes, with its direction (`.dir`) and highest value (`.max`) |

Alarms come at a gale (17.2 m/s), waves above 4 m, a surge of 0.6 m, moderate icing and falling pressure. What is dangerous differs from
harbour to harbour, so set your own limits. Wind counts at the height of the sensor, which on buoys is often 3 to 5 m: at 10 m it is some
10 % stronger.

## How far to trust it

- The formulas give the results of the published examples and tables of the agencies, which the tests of SignalsMesh check. The packs
  have run with made-up readings and with public stations, not with instruments of our own yet.
- The indexes are for watching the air and water now. Reports to a regulator have rules about calibration, how much data an hour or a
  day needs, and averages over years, which these packs do not follow.
- An hour counts as soon as it has one good reading, also when the others are missing.
- Do not use the met-ocean results alone to decide whether a vessel may go out.

The functions behind all this work in any formula: see [Air, water and sea](../README.md#air-water-and-sea) in the reference.
