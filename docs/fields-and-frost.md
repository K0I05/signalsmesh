# Fields and frost: know a harmful night in the evening

Draw your fields, say what grows on them and at which growth stage it is. Every hour the server works out how cold the next 24 hours
get at the lowest spot of each field, compares that with what the crop stands, and warns. The next morning it writes down how good it
was. It also counts growing degree days, and [when to water](irrigation.md).

It only advises. Nothing here starts a pump, a fan or a heater, and nothing here ever stops one.

![Four fields on the map, coloured by tonight's frost, with the reasons beside them](images/fields-map.png)

The farm and its weather in these pictures are made up.

## What you need

- **Nothing but a field, to start.** The public weather forecast is enough for a first outlook in Canada and the United States.
- **Better: a weather station at the field** that sends air temperature, and if it can, humidity and wind. The outlook then starts from
  what it measures, and learns night by night how the field differs from the forecast. Any device that sends to SignalsMesh will do.

## Add a field

1. Open **Fields** in the menu and press **Add field**. You need the role editor.
2. Click around the field on the map. Drag a corner to move it.
3. Choose the crop and its growth stage. The form shows what the crop stands and who published it. If your advisor gives you other
   numbers, tick **Use my own limits**. For a crop that is not in the list, choose **Another crop**.
4. Choose the weather station.
5. Say how much colder the **low spots** get on a clear, calm night. Cold air flows downhill like water and collects there. Put a
   thermometer in the lowest spot for a night or two and compare. Without this, the outlook is for the height of the station.

![The settings of a field](images/fields-setup.png)

The outlook comes within a few minutes. **Change the growth stage as the season goes on**, on the page of the field. An apple bud at
silver tip stands -9 °C, and in full bloom only -2 °C, so an old stage gives a wrong answer.

## Read the outlook

| | What it means |
|---|---|
| **No frost** | More than 2 °C above the limit of the crop |
| **Advisory** | Within 2 °C of the limit. Look again before you go to bed |
| **Warning** | At or below the limit of the first damage, which for fruit trees is about 10 % of the buds |
| **Severe** | At or below the limit of heavy damage, about 90 % of the buds. Not every crop has a published one |

![A field during a frost night, with the measured and the expected temperature](images/fields-night.png)

The chart shows the air and the **wet bulb** at the lowest spot. The wet bulb is how cold something wet gets while water evaporates from
it. It is colder than the air when the air is dry, and it decides when sprinklers have to run: start them before the wet bulb reaches
the limit, not the air, and let them run until the ice has melted. If the wind is above about 4.5 m/s, water can do more harm than good,
and the page says so.

Once a night gets close, the server looks at the station every minute. What it measures counts, also when the forecast said otherwise.

## Be warned

Install the starter pack **Fields and frost**. It brings an alarm for each level, one for a station that went silent, and a dashboard. Then
add a notification for these alarms under **Alarms**, by email, webhook, or [text and call](alarm-calls.md).

![The dashboard of the starter pack](images/fields-dash.png)

## Degree days

Growing degree days say how much warmth a crop has had, which tells better than the calendar when it blooms, and when pests appear. Set
**Count from** to the day on which you start counting. The server fills in the days for which the station already has readings. A day
with too few readings is left out and counted as missing, not guessed.

There are four ways to count: the average of the lowest and highest temperature less a base; the same with a cap, as is usual for corn;
a sine wave, for days that begin below the base; and corn heat units, as in Ontario and Atlantic Canada.

## How good is it?

We tried it on 889 real spring nights, from 11 April to 2 June 2026, at 17 stations in the northeastern United States and Michigan, with
the forecasts of the US National Blend of Models as they stood at 6 in the evening.

| | Airports (9) | Road weather stations, 8 to 40 km from the forecast's place (8) |
|---|---|---|
| Nights | 473 | 416 |
| Average error of the night's low, forecast alone | 1.40 °C | 1.98 °C |
| With the station and what was learned | 1.22 °C | 1.32 °C |
| Nights at -2.2 °C or colder | 20 | 20 |
| Of those, with a warning in the evening | 10 | 8 |
| Of those, with an advisory or a warning | 19 | 16 |
| Warnings without such a night | 0 | 1 |

So **a warning in the evening is nearly always right, but only about half of the harmful nights get one.** Most of the others got an
advisory. Take an advisory seriously, and leave the alarms on for the night.

What we did not check: real orchards and fields, the weather forecast of Environment Canada, and how much colder low spots get, which
is your own number. The page of each field shows how far off the outlook was at your station; watch it for some weeks before you rely
on it.

## What it does not know

- **How hard the buds are.** After warm days they stand 2 °C less or worse, after cold ones more. The limits are averages.
- **How long it lasts.** The limits of fruit trees are for half an hour. A few minutes harm less, a whole night more.
- **Frost on the ground.** Leaves under a clear sky get colder than the air, and flowers near the ground colder than a station at 2 m.
- **When potatoes and other vegetables freeze.** We found no limit that we could name a source for, so they are in the list for their
  [water](irrigation.md) only. Use your own limits.

## Try it without a farm

`smctl farm-sim` sets up a small farm with an orchard, strawberries, a vineyard, corn and [potatoes](irrigation.md#try-it-without-a-field), and plays its weather station through a frost
night:

```sh
smctl farm-sim my-workspace --at 45.10,-64.40
```

The coldest moment comes at 5 in the morning. With `--low-in 9h` it is evening now, and with `--low-in 2h` the frost has begun. Leave the
program running, or the station goes silent. It adds nine things labelled `farm=simulated`, so use a workspace of its own.

The settings, streams and requests are in the [reference](../README.md#fields-and-frost).
