# Road forecast: ice and grip in the next 24 hours

A road weather station tells how the road is now. With this, the server also works out every hour how it will be: how cold the
road gets, whether water, ice, snow or frost lies on it, how much grip that leaves, and how sure that is.

![The road forecast of a station: ice is likely from the afternoon on](images/forecast.png)

The places and readings in these pictures are made up.

## What you need

- A station that reports a **road surface temperature**, the **air temperature** and the **dew point or humidity** at least every
  hour. One that `smedge` reads needs nothing else. See [below](#other-stations) for others.
- Its **position**. Most stations report it; else set the server attributes `latitude` and `longitude`.
- For the best result a weather forecast from outside, see [below](#where-the-weather-comes-from). Without one the server uses the
  station alone, which is good for some hours.

## Switch it on

1. Open the station under **Devices**, choose the tab **Road forecast** and press **Set up the road forecast**.
2. Say what the road is like there. **Open sky** is how much of the sky the road sees: a road between trees or rock walls stays
   warmer at night. A **bridge** cools from below too, so it freezes first. Leave **Salting and ploughing** as it is, unless you know
   better; see [below](#salted-roads).

   ![The settings of a road forecast](images/forecast-setup.png)

3. Press **Save**. The first forecast comes in a few minutes. A station that just began to send gets it after the next full hour.
4. For the warnings, install the starter pack **Road weather** and give the station the label `kind=road-weather`. If you have the
   pack already, install it again; that also puts back the pack's own limits.

To switch it on for many stations at once, set the server attribute `road_forecast` to `{"enabled": true}` on each through the
API or `smctl`.

## Read it

The sentence on top says what matters most: whether and when something frozen is likely, and why. Below it:

- **Road temperature.** White is measured, blue is forecast, and the band is where it will likely be. The strip at the bottom is
  what lies on the road.
- **Grip** goes from about 0.8 on a dry road to 0.1 on wet ice. If the station has a grip sensor (`pavement1.friction`), the forecast
  starts from what that measures. If not, it is an estimate from what lies on the road, and the band is wider.
- **Chance of ice** is how many of 30 runs with slightly different weather and salting end up with something frozen on the road.
- **Weather from** shows the same road with another weather forecast. The server works all of them out, so you can compare them.

## Where the weather comes from

How the road will be depends mostly on the weather to come. The server gets every forecast there is for the place, corrects each by
what the station measures, and works out the road with each:

| Weather from | Where | |
| --- | --- | --- |
| **Environment Canada** | Canada and the north of the United States | the high resolution model, four times a day |
| **National Weather Service** | the United States | the forecast of the local office, looked at every hour |
| **Airport near by** | within 50 km of an airport with a forecast, anywhere | wind, clouds, rain and snow as the airport expects them. It says nothing about temperatures, so those come from one of the two above, and so does what comes after its end |
| **Your own source** | anywhere | a forecast that you [send yourself](#send-your-own-forecast) |
| **This station alone** | anywhere | nothing from outside |

Under **Which weather did best here** the tab shows how far off each one was at this station: the road 6, 12 and 24 hours ahead, the
air 12 hours ahead, and how many of the hours below 0 °C it foresaw.

![Four forecasts compared at one station](images/forecast-sources.png)

The numbers in this picture are made up. We have not measured yet which source does better in which region.

If you leave **Weather** on **The forecast that did best here**, the server begins with Environment Canada, or the National Weather
Service where that has none. It changes to another when that was at least 5 % closer 6 and 12 hours ahead, on 5 or more of the last 30
days that both have. Alarms go by the one in use. If you choose one yourself, that is used as long as it can be had; if not, the best
of the others is, and the tab says why.

A few weeks at one station say little about ice, which is rare. Do not read much into small differences.

The server has to reach `geo.weather.gc.ca`, `api.weather.gov` and `aviationweather.gov` for this. It asks for areas and sends no names.

### Send your own forecast

If you pay for a forecast, or make one, send it to the station it is for. An API key or a person with the role editor can do that:

```sh
curl -X PUT https://your-server/api/v1/devices/DEVICE_ID/weather-forecast \
  -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" -d '{
    "name": "Our weather office", "issued": "2026-12-28T18:00:00Z",
    "hours": [{"time": "2026-12-28T18:00:00Z", "air": -1.5, "dew": -3, "wind": 4, "cloud": 90, "precip": 0.6, "snow": 100}]}'
```

It takes at least the next 24 hours, with at most 6 hours between two times. `air` and `dew` are in °C (`humidity` in % does instead of
`dew`), `wind` in m/s, `cloud` and `snow` (how much of what falls is snow) in %, and `precip` in mm/h. A new one replaces the last one.

## Salted roads

Most roads with a weather station are salted and ploughed in winter, so water on them stays liquid well below 0 °C. The forecast counts
on that as far as the station shows it: hours in which something wet stayed liquid below -1 °C speak for a crew that keeps the road
open, hours with ice or snow speak against. Older hours count for less, and until it has seen some it takes the road for a fairly well
kept one. In the settings you can also say **Yes** or **No**.

![A road that stays open only if it is salted](images/forecast-salt.png)

The forecast says what comes **if the crew does its work as usual**. So where the road would freeze without that, it says from when.
Below about -15 °C salt does less and less, and the forecast takes that into account.

## Warnings

When ice is likely within 6 hours in spite of salt, and there is none yet, the pack raises the alarm **Ice likely within 6 hours**.
When the road stays open only if it is salted, the alarm is **Freezes within 6 hours unless salted**. The station then shows on the map and under **Needs attention**. Ice that a sensor already sees raises the alarm **Ice or snow on the road** as before.

![Three stations that need a look: two will be icy, one has to be salted](images/overview-ice.png)

A forecast never changes a sign by itself. To propose a message, make an automation on the stream `forecast.ice_soon` with
**Ask first**, so that an operator decides. See [A highway corridor](highway-corridor.md).

## How far to trust it

Every forecast is compared with what the station measures when its time comes. The tab shows that for the last 30 days, 1 to 24 hours
ahead, next to the error you would have had if the road had just stayed as it was.

![How forecasts did at one station](images/forecast-low.png)

The numbers in this picture come from made-up weather and look better than a real road will.

We tried the model on five real stations in Iowa, in the winter of 2024/25, every six hours. Half of the winter was used to tune it.
This is the other half, from 15 January to 27 February, as the average error of the road temperature:

| Ahead | With a public forecast | Station alone | If it had stayed as it was |
| --- | --- | --- | --- |
| 1 h | 1.0 °C | 0.9 °C | 0.8 °C |
| 3 h | 1.5 °C | 1.6 °C | 2.9 °C |
| 6 h | 2.3 °C | 2.7 °C | 6.3 °C |
| 12 h | 2.7 °C | 3.9 °C | 8.3 °C |
| 24 h | 2.6 °C | 5.5 °C | 4.6 °C |

So the station alone is good for some hours, and after that the public forecast is clearly better.

Those were American forecasts. With the ones of Environment Canada we tried 19 stations in Ontario and one in Maine, from 1 to 27
December 2026: the road temperature was off by 1.8 °C after 6 hours, 1.7 °C after 12 and 1.4 °C after 24, against 3.3, 3.9 and 2.8 °C
if the road had stayed as it was. It was about 0.8 °C too cold.

Salt was then tuned on 39 stations in Ontario and tried on 20 others, in the same weeks. This counts the hours for which a frozen road
was forecast, and what the sensor in the road saw:

| Ahead | Forecast frozen, and was not | Without salt in the model | Frozen hours that were foreseen | Without salt in the model |
| --- | --- | --- | --- | --- |
| 1 to 3 h | 40 of 90 | 216 of 275 | 50 of 70 | 59 of 70 |
| 4 to 8 h | 59 of 117 | 192 of 265 | 58 of 129 | 73 of 129 |
| 9 to 15 h | 52 of 114 | 297 of 382 | 62 of 201 | 85 of 201 |
| 16 to 24 h | 66 of 122 | 564 of 661 | 56 of 226 | 97 of 226 |

As alarms: of 25 times that ice came within 6 hours, **Ice likely** alone foresaw 7, with 9 false ones. Together with **Freezes unless
salted** it was 13, with 24 false ones. Without salt in the model it was 17, with 101 false ones. Keep in mind:

- Counting on salt has a price: some real ice is missed that the forecast used to foresee. Do not take silence for a safe road.

- The road was within the band 55 to 66 % of the time in that half, less than the 80 % it aims for. It is less sure than it looks.
- Grip has **not** been checked against a real road, for want of readings. The curve from surface to grip is our own.
- It does not know when a crew was out. It learns from the state that the sensor reports how well the road is usually kept.
- Ice sensors err too, and see one spot. A few stations had most of the ice in this test.
- It is for the spot where the sensor is. A shaded bend a kilometre on can freeze earlier. For whole roads, see
  [Road forecast for a network](road-network.md).

Watch the scores for some winter weeks before you act on it, and let people decide.

## Other stations

If your station names its streams differently, say so in the server attribute `road_forecast`:

```json
{"enabled": true, "streams": {"road": "road_temp", "air": "air_temp", "humidity": "rh", "grip": "grip"}}
```

| Name | What it is |
| --- | --- |
| `road`, `air`, `dew`, `humidity` | temperatures in °C, humidity in %. `road`, `air` and one of the others are needed |
| `wind`, `cloud`, `solar`, `precip`, `precipType` | m/s, eighths of the sky, W/m², mm/h, and a word that begins with `rain` or `snow` |
| `condition`, `depth`, `freezePoint`, `grip` | a word such as `dry`, `moist`, `wet`, `slush`, `snow`, `frost` or `ice`; mm; °C; 0 to 1 or % |
| `below` | temperature below the road in °C; `belowDepth` beside `streams` says how deep, in m |

All settings are under [Road forecasts](../README.md#road-forecasts) in the reference.
