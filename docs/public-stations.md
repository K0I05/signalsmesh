# Public stations: airports, roads, buoys, rivers and tide gauges as devices

Many weather, road, air and water stations publish their readings. The server can read them for you, and each becomes a device of yours: with a
place on the map, history, charts, alarms and quality checks, like the ones you own. It can only be read, so it takes no commands and has
no token.

![Finding stations on the map](images/stations-find.png)

The stations in these pictures are made up.

## Add some

1. Under **Devices**, press **Add public stations**.
2. Choose where from, and move the map to the part you want. Press **Find stations here**.
3. Click them on the map or in the list, and press **Add**. Up to 200 go in at once. The first readings come within a minute.

| From | What | Looked at every |
| --- | --- | --- |
| **Airports, worldwide** | Airport reports (METAR), also of automatic ASOS and AWOS stations: weather, visibility, clouds, wind | 10 minutes |
| **Canada: weather and road stations** | Environment Canada and its partners: airports, buoys, forests, farms, and roads in Ontario, British Columbia, Nova Scotia, New Brunswick and Prince Edward Island | 10 minutes |
| **United States: weather stations** | All that report to the National Weather Service | 10 minutes |
| **United States: road weather stations** | Beside highways of about 40 states, with the temperature of the road where it is published | 10 minutes |
| **Buoys and coastal stations** | Waves, wind, pressure and temperatures of about 800 buoys, platforms and stations on the coast, also those of Environment Canada | 10 minutes |
| **Canada: tide gauges** | Water level of the Canadian Hydrographic Service on the coasts, the St. Lawrence and the Great Lakes, with the predicted tide | 10 minutes |
| **United States: tide gauges** | Water level of NOAA's gauges on the coasts and the Great Lakes, with what the tide tables foretold | 12 minutes |
| **Canada: Air Quality Health Index** | The index of about 120 towns, new every hour | 15 minutes |
| **United States: rivers and lakes** | Water level and flow at about 10,000 stations of the Geological Survey, some with temperature, oxygen, pH, conductivity and turbidity | 30 minutes |

None of them needs an account or a key. The device page names the source, and says so when a station has nothing new.

![A tide gauge as a device](images/stations-device.png)

## What to know

- They get the label `kind`: `weather-station`, `road-weather`, `tide-gauge`, `met-ocean`, `air-quality`, `water-quality`, or `river-gauge`
  for level and flow alone. Rules and dashboards for your own stations of that kind cover them too, such as those of the packs for
  [air, water and sea](air-water-sea.md). To keep them apart, write `kind=public-weather` under **More labels**
  when you add them. All have a label `feed`.
- Units are the same as everywhere here: °C, m/s, hPa, mm. Readings that the source itself marked as bad are left out.
- They count as devices of your workspace, for its limits too.
- Not every station in the list reports all year. A forest station may have nothing in winter. Its page then says that there is no
  current reading.
- Only some road stations publish the temperature of the road. Those of the Atlantic provinces have air, wind and rain only.
- The search for weather stations in the United States finds those around the middle of the map, not all that you see.
- A reading arrives here some minutes after it was taken, and airports send one an hour in calm weather. Do not use them where seconds count.
- Tide gauges on the coast count from the mean of the lower low waters (MLLW), those on the Great Lakes from IGLD 1985.
  Those of Canada count from the chart datum of the place. The level of a river counts from a zero of its own, so do not compare two.
- The data of the **Canadian tide gauges** have a licence that you accept by using them: not for navigation, not for commercial use, and
  not to be passed on to others. So do not share these devices with another organization, and ask the
  [Canadian Hydrographic Service](https://tides.gc.ca/en/licence-agreement) first if you work for a customer.
- That service allows 30 requests a minute. When you add many of its gauges at once, some get their first predicted tide some minutes
  later.
- Buoys that are ashore for the winter are not in the list. Add them when they are back in the water.
- Figures of rivers in the United States are provisional, and the Geological Survey may correct them later. Where a station has several
  sensors for the same, for example at several depths, you get one of them, always the same.
- The Air Quality Health Index comes without the pollutants behind it, so there are no charts of them.

## Any other source

An integration can fetch a web address on a schedule, when it answers with JSON. That also works for paid services with your own key.

1. Under **Integrations**, save your key as a **secret**.
2. Press **New integration** and choose **Any web address, fetched on a schedule**.
3. Write the address with `${secret:NAME}` where the key belongs, and say where in the answer the name of the station, the time and the
   readings are.
4. Press **Test** and **Fetch now** to see what comes out. Nothing is stored by that.

This would be the one for the stations of Synoptic Data, with an account there:

| Field | Value |
| --- | --- |
| Web address | `https://api.synopticdata.com/v2/stations/latest?stid=KAAA,KBBB&units=metric&token=${secret:synoptic}` |
| Array of messages path | `STATION` |
| Device key path | `STID` |
| Time path | `OBSERVATIONS.air_temp_value_1.date_time` |
| Extra fields | `temperature=OBSERVATIONS.air_temp_value_1.value, wind_speed=OBSERVATIONS.wind_speed_value_1.value` |

It follows their documentation. We have no account, so nobody has tried it yet.

All settings are under [Public stations](../README.md#public-stations) in the reference.
