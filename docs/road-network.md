# Road forecast for a network: which kilometre freezes first

A weather station knows one spot of the road. Most of a network has none. With this, the server cuts whole roads into stretches of
about a kilometre and forecasts each of them every hour, for the next 24 hours: how cold it gets, and whether it will be dry, wet or
slippery.

![A map of three roads, coloured by what is expected on each kilometre](images/road-network.png)

The roads, places and station readings in these pictures are made up. The weather and the heights are real.

## What you need

- The **lines of your roads**. You can read them from a file or draw them.
- For a good result, **road weather stations** with a [road forecast](road-forecast.md) on or near the roads, in the same workspace or
  in one below it. They correct the forecast by what they measure. Without any, the server goes by the weather forecast alone.
- The public weather forecast, which the server gets by itself. It covers Canada and the north of the United States. Elsewhere the
  server goes by the weather at the nearest station.

## Add your roads

### From a file

1. Open **Road forecast** in the menu and press **Add roads from a file**, or **Add roads** if there are some.
2. Choose a GeoJSON file with the lines of the roads, in degrees, and press **Read the file**. Nothing is added yet.

   ![Choosing roads from a file](images/road-import.png)

3. Pick the roads that you look after and press **Add**. Each becomes an asset with the label `kind=road-segment`. The first forecasts
   come within a few minutes.

Lines with the same name that meet become one road, and roads over 50 km are divided. A line is a bridge if its property `bridge` says
so, and concrete if `surface` begins with `concrete`. If the name is in an unusual property, type which one.

Pieces under 500 m that touch no other line of their name are left out.

For Canada, the [National Road Network](https://open.canada.ca/data/en/dataset/3d282116-e556-400c-9306-ca1a3cada77f) has every road
with its bridges and pavement, free of charge. The free tool `ogr2ogr` makes GeoJSON of its GeoPackage files, for example with all
numbered roads of New Brunswick:

```sh
curl -O https://geo.statcan.gc.ca/nrn_rrn/nb/nrn_rrn_nb_GPKG.zip && unzip nrn_rrn_nb_GPKG.zip
ogr2ogr -t_srs EPSG:4326 -where "RTNUMBER1 <> 'None'" roads.geojson \
  NRN_RRN_NB_GPKG/NRN_NB_15_0_GPKG_en.gpkg NRN_NB_15_0_ROADSEG
```

The numbers in the file names change with each edition. Such a file has each direction of a divided highway as a road of its own.

The file may have up to 32 MiB, and you can add up to 500 roads at a time.

### By hand

Make an asset under **Assets**, draw its line in the tab **Position**, and switch the forecast on in the tab **Road forecast**.

## Read the map

The colour is what is expected on the road at the hour that you choose with the slider. **▶** plays the next 24 hours. A dashed line has
no weather station within 30 km, so it is less certain. **Radar** shows the rain and snow of now on top.

The list beside the map has the roads that need someone soonest on top.

## Look at one road

Click a road. The chart shows all of it at once: its length from left to right, the next 24 hours from top to bottom. Marks below it are
bridges. Click a place in it to see that stretch closely.

![One road: a chart of its length over 24 hours, and one stretch closely](images/road-stretch.png)

The words mean the same as in the [forecast of a station](road-forecast.md#read-it), and so does the [salt](road-forecast.md#salted-roads):
the forecast counts on the crew as far as the nearest station shows it, and says where the road would freeze without.

## Tell it what a road is like

**Settings** below the chart has the pavement, the length of a stretch and the parts that differ:

- **Bridges** cool from below too and freeze first. This matters most, so check that they are all there.
- **Sky hidden** is for trees, walls and buildings, which the server does not know. The shade of hills it finds by itself.
- **Pavement** is asphalt or concrete.

![The settings of a road](images/road-settings.png)

## Warnings

Install the starter pack **Road weather**, again if you have it already; that also puts back the pack's own limits. It raises **Ice likely
on the road within 6 hours**, and **Road freezes within 6 hours unless salted**, for each road with the label `kind=road-segment`. The
stream `forecast.ice_where` says where, such as `km 5.0 to 5.1`, and `forecast.ice_km_6h` on how many kilometres.

## How it works

How warm a stretch is follows from the forecasts of the stations around, each of which has its own measurements in it. Near ones count
more, and one that is lower down counts as warmer: 0.6 °C for each 100 m. What is different about the place itself, a bridge, shade or
concrete, is what the model of the road says that it changes, in the weather there. More than about 100 km from any station the model
with the local weather takes over. Water, ice, snow and salt are then followed on that surface.

The heights come from [Terrain Tiles](https://github.com/tilezen/joerd/blob/master/docs/attribution.md) on Amazon Web Services. The
server needs to reach `elevation-tiles-prod.s3.amazonaws.com` once for each road, and works without. It asks for map squares of
about 7 km, and sends no names.

## How far to trust it

We tried it on snowploughs in Minnesota that measured the road as they drove, in January and February 2015, with forecasts of the American
weather model of that time. Half of the weather stations were hidden, and the road was forecast from the others. This is the average error
of the road temperature, over 8,287 comparisons:

| Ahead | From the nearest station alone | This forecast |
| --- | --- | --- |
| up to 1 h | 1.5 °C | 1.3 °C |
| 2 to 6 h | 1.9 °C | 1.8 °C |
| 7 to 14 h | 2.4 °C | 2.2 °C |

Within 15 km of a station it was off by 1.6 °C on average, beyond 30 km by 2.1 °C. The road was in the likely range 76 to 82 % of the
time, as it should be with 80 %. Keep in mind:

- Each plough's thermometer was corrected by how it was off on other days. They are not laboratory instruments.
- Minnesota is flat. How much colder it is higher up was **not** checked, nor what bridges, shade and concrete change. Those come from
  physics.
- What lies on the road was not checked at all. For stations, see [how that did](road-forecast.md#how-far-to-trust-it): ice is much harder than
  temperature.

You can see how well it does in your network: each station within 30 km of a road is also forecast from the others, as if it were not
there, and compared with what it measures. That is in the tab **Road forecast** of the station, under **Which weather did best here**, as **The
stations around, as if this one were not there**.

It helps to decide where to look first. It does not replace a look at the road.

## For programs

`GET /api/v1/resources/{id}/stretches` gives a road with all its stretches, and `GET /api/v1/stretches?workspace=` all roads in short. See
[Road forecasts for a network](../README.md#road-forecasts-for-a-network) in the reference.
