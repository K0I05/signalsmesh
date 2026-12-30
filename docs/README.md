# SignalsMesh guides

Step-by-step guides with pictures, from a first reading to a control room for a road. For every setting and field, the
[main README](../README.md) is the reference; these pages say where to click and in which order.

**They are in the app too,** with a search and without the internet: press **?** on any page, or open **Help and guides** in the menu.

The places, companies and people in the pictures are made up, and the roadside equipment is simulated. SignalsMesh has been
tried with [simulators](https://github.com/K0I05/its-simulators) only, not with real roadside equipment yet.

## Where to start

- **You want to try it:** [Getting started](getting-started.md) takes about ten minutes and needs only Docker.
- **You run a road:** do the first two steps of [Getting started](getting-started.md), then [A highway corridor](highway-corridor.md).
- **You look for one thing:** [How do I …?](how-to.md).
- **Something does not work:** [When something does not work](troubleshooting.md).
- **Somebody gave you an account:** [Finding your way](finding-your-way.md), then the page about what you do.
- **You look after the server:** [Running a server](administration.md).

## Start here

| Guide | What it shows |
| --- | --- |
| [Getting started](getting-started.md)<br>Install it, add a device, see its readings | [<img src="images/food-dashboard.png" width="420" alt="A dashboard with the temperatures of a warehouse and a shop">](getting-started.md) |
| [Finding your way](finding-your-way.md)<br>Menu, workspaces, search, your account, on a phone | [<img src="images/overview.png" width="420" alt="The Overview page with its map and what needs attention">](finding-your-way.md) |
| [How do I …?](how-to.md)<br>Short answers to what people want to do, with links | |
| [The ideas behind it](ideas.md)<br>What the words mean, which tool is for which job, good habits | |
| [When something does not work](troubleshooting.md)<br>No data, no alarm, no message on the sign: what to look at first | |

## Watch and act

| Guide | What it shows |
| --- | --- |
| [The map and systems](systems.md)<br>Hundreds of devices on one map, equipment that does one job as one item, templates | [<img src="images/system.png" width="420" alt="A wind warning with its state, limit and equipment">](systems.md) |
| [Replay](replay.md)<br>Any moment of the past on the map, with its alarms, equipment and what people did | [<img src="images/replay.png" width="420" alt="The map at the moment when a brook reached a road, with a line of the alarms">](replay.md) |
| [Dashboards](dashboards.md)<br>Tiles, pickers, drawings, public links | [<img src="images/dashboard-edit.png" width="420" alt="A dashboard being edited">](dashboards.md) |
| [Alarms](alarms.md)<br>Rules, acknowledging, shelving, the operator log | [<img src="images/alarms.png" width="420" alt="The Alarms page with open alarms">](alarms.md) |
| [Alarms by text and phone call](alarm-calls.md)<br>Call people one after the other until somebody answers | [<img src="images/calls-phones.png" width="420" alt="An alarm on two phones, one of them in a call">](alarm-calls.md) |
| [Flows, automations and reports](processing.md)<br>Averages, formulas, actions, emailed summaries | [<img src="images/flow-builder.png" width="420" alt="The flow builder with a live preview">](processing.md) |
| [Relationships](relationships.md)<br>What feeds, measures, controls and serves what, what a failure affects, and which alarm explains others | [<img src="images/relations-diagram.png" width="420" alt="An arena as a diagram, with what a stopped pump affects">](relationships.md) |
| [Warnings you set up yourself](warnings.md)<br>Which readings, which levels, what each sign shows | [<img src="images/warning-system.png" width="420" alt="A road condition warning with messages that wait for a yes">](warnings.md) |
| [Data quality](data-quality.md)<br>Which readings to trust, and what happens with the others | [<img src="images/quality-tab.png" width="420" alt="The Quality tab of a station with a broken road sensor">](data-quality.md) |
| [Data delivery and uptime](data-delivery.md)<br>Monthly figures for a contract: expected and received, feed, outages | [<img src="images/delivery-preview.png" width="420" alt="A report with the delivery, feed and uptime of eight weather stations">](data-delivery.md) |

## Connect and set up

| Guide | What it shows |
| --- | --- |
| [Devices](devices.md)<br>Labels, CSV import, equipment behind an edge node, attributes, commands, tags, other networks, firmware | [<img src="images/device-panel.png" width="420" alt="The page of one freezer with a chart of its temperature">](devices.md) |
| [LoRaWAN sensors](lorawan.md)<br>Gateways, sensors, payload formats, and what to do when one does not join | |
| [Public stations](public-stations.md)<br>Airports, roads, buoys, rivers, tide gauges and air quality of others as devices | [<img src="images/stations-find.png" width="420" alt="Public stations on a map, to add as devices">](public-stations.md) |
| [Measurement and calibration](measurement.md)<br>4-20 mA signals, broken sensors, tanks, flow totals, when each instrument is due | [<img src="images/calibrations.png" width="420" alt="The calibrations of five tanks, one overdue and one failed">](measurement.md) |
| [Starter packs](starter-packs.md)<br>Ready-made rules and dashboards for one kind of work | [<img src="images/packs.png" width="420" alt="The page with the starter packs">](starter-packs.md) |
| [Workspaces and sharing](sharing.md)<br>Who sees what, inside and outside your organization | [<img src="images/share-dialog.png" width="420" alt="The dialog that shares devices with another workspace">](sharing.md) |
| [Running a server](administration.md)<br>Users, quotas, safety, backups, updates | [<img src="images/admin.png" width="420" alt="The Admin page">](administration.md) |

## Roads and traffic

| Guide | What it shows |
| --- | --- |
| [A highway corridor](highway-corridor.md)<br>Signs, weather, detectors, signals, cameras, approvals, incidents | [<img src="images/corridor-dashboard.png" width="420" alt="The dashboard of a road with its map, camera, signs and alarms">](highway-corridor.md) |
| [Incidents and work zones across agencies](across-agencies.md)<br>Share a live incident, plan road work, read and publish work zone feeds | [<img src="images/work-zones-map.png" width="420" alt="The Overview map with work zones of two agencies and an incident">](across-agencies.md) |
| [High wind warnings](high-wind.md)<br>Gusts on signs, beacons above a limit | [<img src="images/wind-dashboard.png" width="420" alt="The high wind dashboard with gusts and signs">](high-wind.md) |
| [Road forecast](road-forecast.md)<br>Ice and grip in the next 24 hours, and how far to trust it | [<img src="images/forecast.png" width="420" alt="A road forecast that expects ice from the afternoon on">](road-forecast.md) |
| [Road forecast for a network](road-network.md)<br>Which kilometre freezes first, on a map by the hour | [<img src="images/road-network.png" width="420" alt="Roads on a map, coloured by what is expected on each kilometre">](road-network.md) |
| [Winter maintenance](winter-maintenance.md)<br>When to plow and salt each route, why, and what was done | [<img src="images/winter-plan.png" width="420" alt="Advice for a plow route with a comparison of choices">](winter-maintenance.md) |
| [Vehicles](vehicles.md)<br>Trucks on the map, their trips, and when each road was last plowed and salted | [<img src="images/road-service.png" width="420" alt="Roads coloured by how long ago they were plowed">](vehicles.md) |

## Weather, fields, air and water

| Guide | What it shows |
| --- | --- |
| [Weather radar](weather-radar.md)<br>Rain and snow on maps, warnings before they reach a road | [<img src="images/radar-map.png" width="420" alt="The Overview map with the weather radar">](weather-radar.md) |
| [Weather alerts](weather-alerts.md)<br>Official alerts of Canada and the US on your roads: alarms, emails, sign messages | [<img src="images/weather-alerts-map.png" width="420" alt="The Overview map with the areas of two weather alerts over a road">](weather-alerts.md) |
| [Fields and frost](fields-and-frost.md)<br>Which field gets a harmful frost tonight, by crop and growth stage | [<img src="images/fields-map.png" width="420" alt="Four fields on the map, coloured by tonight's frost">](fields-and-frost.md) |
| [Irrigation](irrigation.md)<br>When a field needs water, how much, and a valve that a person opens | [<img src="images/water-field.png" width="420" alt="A potato field that needs water tonight, with what is left in the soil">](irrigation.md) |
| [Livestock barns](barns.md)<br>Heat stress, stale air, fans, power and water, with a call when a fan stops | [<img src="images/barn-dashboard.png" width="420" alt="The dashboard of a dairy barn in which a fan stands still">](barns.md) |
| [Floods](floods.md)<br>When a stream or culvert gets onto the road, signs before it does, and every high water before | [<img src="images/flood.png" width="420" alt="A brook that rises towards the road in heavy rain">](floods.md) |
| [Parking](parking.md)<br>Free spaces now, how full each street and lot usually is, and cars that stay too long | [<img src="images/parking.png" width="420" alt="A street with its spaces, some free and some taken">](parking.md) |
| [Waste bins](waste-bins.md)<br>When each bin will be full, and a short round of those that need it | [<img src="images/waste.png" width="420" alt="A round of waste bins on a map, with the stops in order">](waste-bins.md) |
| [Air, water and sea](air-water-sea.md)<br>Air quality indexes, river and lake probes, buoys and tide gauges | [<img src="images/air-dashboard.png" width="420" alt="The air quality of a town while smoke arrives">](air-water-sea.md) |

## Buildings

| Guide | What it shows |
| --- | --- |
| [Buildings](buildings.md)<br>What runs although nobody is there, since when and at what cost, how buildings compare, a page for each tenant, rooms on a drawing and other temperatures | [<img src="images/building.png" width="420" alt="A town hall whose heating runs through the weekends">](buildings.md) |

## For developers

| Guide | What it shows |
| --- | --- |
| [How it is built](design.md)<br>For developers: the design, the choices and the roadmap | |

## Changing these pages

**Every change to what people see or set up comes with a change to its guide,** in the same pull request.

- The app's help is made from this folder and the main README when the web app is built (`web/help-plugin.ts`). The tables above
  decide which guides it has, in which order and with which words, so list a new one here. The build stops at a link, picture or
  heading that does not exist, and at a guide that is not listed.
- Each page of the app names its guide in `web/src/menu.ts`, and forms do with `help="guide#heading"`. If you rename a heading, the
  build tells you which of them to change.
- The pictures are in `images/`, taken at 1.5 times the size in the dark theme. When you change a page of the app that is shown
  here, take its picture again. Use made-up names and places, and never a picture of a real installation.
