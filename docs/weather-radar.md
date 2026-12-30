# Weather radar: rain and snow on the map, and on its way

The server can show the public weather radar of North America on its maps, and warn up to an hour before rain, snow or freezing rain
reaches a road.

![The radar on the Overview map](images/radar-map.png)

The roads in these pictures are made up. The radar is real.

## What you need

- A way out from the server to Environment Canada (`geo.weather.gc.ca`), and to Iowa State University
  (`mesonet.agron.iastate.edu`) for the US radars. Browsers need none: they get the radar from your server.
- Places in Canada or the mainland United States, and roughly up to 200 km around. In the far north there are no radars.

## On maps

Press **Radar** on the Overview map. For a map on a dashboard, tick **Weather radar on top** in the settings of its tile; a public link
to that dashboard shows it too.

- The slider goes from an hour ago to about an hour ahead. ▶ plays it. Times ahead are marked **projected**.
- **Rain** and **Snow** show how much falls, in mm/h of rain or cm/h of snow. A radar only sees an echo, so each of them counts all of it
  as rain, or all of it as snow. **Rain or snow?** tells which it is, but not for the time ahead.
- **Colours** says what they mean.

A new picture comes every 6 minutes, and shows here some 5 to 10 minutes after it was made. The radar sees dots about
1 km wide, and nothing finer is published. The map draws them smoothly, which makes it easier to read but adds no detail, and evens out
the strongest single dots a little. The warnings below go by the dots themselves.

### Another source, or none

Under **Weather alerts**, tab **Settings**, each workspace chooses its radar. Workspaces inside go by the same choice, unless they have
their own.

| Source | Shows | Time |
| --- | --- | --- |
| **Environment and Climate Change Canada**, the usual one | Canada and the mainland United States, 1 km, rain and snow | an hour back, about an hour ahead |
| **US radars (NEXRAD)**, put together by Iowa State University | the mainland United States, about half a kilometre, only how strong the echo is | an hour back, every 5 minutes |
| **None** | nothing, and there are no warnings from the radar either | |

The US service does not always answer at once. The server tries again, and the map fills in what is still missing. While it says **Parts of
this picture are missing**, an empty spot does not mean dry weather.

The US pictures are for maps only. Warnings for roads always come from Environment Canada, because only it says where the rain is going.
There you also choose how far around and from which strength on places are warned that do not say so themselves.

## Warnings for a road

1. Open the road under **Assets**, or a station under **Devices**, and choose the tab **Radar**. A road needs a line
   ([how to draw one](highway-corridor.md)), a station a position.
2. Tick **Watch the radar for this place**, and choose from which strength on it matters and how far around it counts. Left
   empty, the choice of the workspace counts: 5 km and light, unless changed.
3. Install the starter pack **Weather radar** for the alarms. It looks after assets with the label `kind=road-segment` and devices with
   `kind=road-weather`.

![What the radar has for one road](images/radar-tab.png)

| Alarm | |
| --- | --- |
| **Freezing rain … within the hour** | It falls or is coming, however weak. Severity major |
| **Rain or snow … within the hour** | It is coming, and is at least as strong as you chose. It ends when it is there. Severity info |

To propose a message on signs, make an automation on the stream `radar.freezing_rain` or `radar.soon`, with **Ask first**.

## How far to trust it

- The projection moves what the radar sees now along its way. It does not know of showers that form, grow or die in the meantime, so the
  last half hour is much less sure than the first.
- Whether it will be rain or snow is taken from what falls nearest to the road now.
- Very light echoes often dry up before they reach the ground. That is why warnings start from **light** unless you say otherwise.
- A single spot does not count, nor does one single picture end a warning.
- When no new picture comes for 40 minutes, warnings end, and the tab says that the radar cannot tell and why. The map says that
  its pictures are old. No warning does not mean that it stays dry.
- We tried it with the radar of 28 December 2026, but nobody has compared the warnings with what fell on a road yet.

All settings are under [Weather radar](../README.md#weather-radar) in the reference.
