# Road forecast: ice and grip in the next 24 hours

A road weather station tells how the road is now. With this, the server also works out every hour how it will be: how cold the
road gets, whether water, ice, snow or frost lies on it, how much grip that leaves, and how sure that is.

![The road forecast of a station: ice is likely from the afternoon on](images/forecast.png)

The places and readings in these pictures are made up.

## What you need

- A station that reports a **road surface temperature**, the **air temperature** and the **dew point or humidity** at least every
  hour. One that `smedge` reads needs nothing else. See [below](#other-stations) for others.
- Its **position**. Most stations report it; else set the server attributes `latitude` and `longitude`.
- For the best result a way out to Environment Canada (`geo.weather.gc.ca`) from the server, and a place in Canada or the north of the
  United States. Without it the server uses the station alone.

## Switch it on

1. Open the station under **Devices**, choose the tab **Road forecast** and press **Set up the road forecast**.
2. Say what the road is like there. **Open sky** is how much of the sky the road sees: a road between trees or rock walls stays
   warmer at night. A **bridge** cools from below too, so it freezes first.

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
- **Chance of ice** is how many of 30 runs with slightly different weather end up with something frozen on the road.
- **With Environment Canada** or **Station alone** shows both ways to do it. The server makes both, so you can compare them.

## Warnings

When ice is likely within 6 hours and there is none yet, the pack raises the alarm **Ice likely within 6 hours**. The station then
shows on the map and under **Needs attention**. Ice that a sensor already sees raises the alarm **Ice or snow on the road** as before.

![Three stations that need a look because ice is likely](images/overview-ice.png)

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

So the station alone is good for some hours, and after that the public forecast is clearly better. Keep in mind:

- The public forecasts in that test were American ones. How it does with those of Environment Canada, your own scores will tell.
- The road was within the band 55 to 66 % of the time in that half, less than the 80 % it aims for. It is less sure than it looks.
- Ice, frost, snow and grip have **not** been checked against a real road, because those stations do not report them reliably.
  The curve from surface to grip is our own.
- It does not know when the road was salted or ploughed, other than from the freezing point and the state that the sensor reports.
- It is for the spot where the sensor is. A shaded bend a kilometre on can freeze earlier.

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

All settings are under [Road forecasts](../README.md#road-forecasts) in the README.
