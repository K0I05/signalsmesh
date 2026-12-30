# Starter packs

A pack brings the device types, calculations, alarm rules and dashboard for one kind of work, ready to change.

![The starter packs](images/packs.png)

## Install one

1. Pick the workspace at the top left. For several sites, take the one that they are all inside.
2. Open **Starter packs** and press **Preview**. It lists what would be added.
3. Press **Install**.
4. Give your devices the label that the pack goes by. They are covered from the next reading on.

![What the cold chain pack adds, before it is installed](images/pack-preview.png)

## Which one

| Pack | Label | Guide |
| --- | --- | --- |
| Environment monitoring: rooms and buildings | `kind=environment` | |
| Cold chain: fridges and freezers | `kind=cold-storage`, freezers also `storage=freezer` | [Getting started](getting-started.md) |
| Energy metering: meters, power and voltage | `kind=energy-meter`, for 120 V also `grid=north-america` | [Voltage](buildings.md#voltage-in-north-america) |
| Municipal building: equipment that runs while closed | `kind=building` | [Buildings](buildings.md) |
| Heating and ventilation faults | `kind=air-handler`, `kind=boiler`, `kind=thermostat` | [Buildings](buildings.md#find-what-is-broken) |
| Ice arena: brine pumps, chillers and the ice | `kind=brine-pump`, `kind=chiller`, `kind=ice-sensor`, `kind=switchboard` | [Relationships](relationships.md) |
| Weather station | `kind=weather-station` | |
| Flood warning | `kind=flood-point`, `kind=water-level`, and the same `site` for the signs | [Floods](floods.md) |
| Parking | `kind=parking`, and the same `guide` for a place and its signs | [Parking](parking.md) |
| Waste bins | `kind=waste-bin`, `kind=waste-area` | [Waste bins](waste-bins.md) |
| Fields and frost | `kind=field` | [Fields and frost](fields-and-frost.md) |
| Irrigation | `kind=field`, `kind=irrigation-valve`, `kind=irrigation-meter`, `kind=soil-probe` | [Irrigation](irrigation.md) |
| Livestock barn | `kind=barn-climate`, `kind=barn-fan`, `kind=barn-power`, `kind=barn-water` | [Livestock barns](barns.md) |
| Air quality, Water quality, Met-ocean | `kind=air-quality`, `kind=water-quality`, `kind=met-ocean` | [Air, water and sea](air-water-sea.md) |
| Road weather | `kind=road-weather` | [Data quality](data-quality.md) |
| Highway corridor | the same `corridor` for all equipment of a road | [A highway corridor](highway-corridor.md) |
| Road condition warning | the same `site` for all equipment of a site | [Warnings you set up yourself](warnings.md) |
| High wind warning | `kind=wind-warning`, `kind=gust-sign`, `kind=wind-beacon` | [High wind warnings](high-wind.md) |
| Weather radar | `kind=road-segment`, or a weather station | [Weather radar](weather-radar.md) |
| Weather alert signs | the same `site` for a road and its signs | [Weather alerts](weather-alerts.md#messages-on-signs) |
| Roadside equipment types: only device types | | [Device types](devices.md#device-types-and-assets) |

The page says for each pack which label it needs.

## Change it, or update it

Everything in a pack is an ordinary rule, dashboard or type that you can change.

**Installing it again updates it, and puts back the pack's own limits and notification settings** on all that still have their
original names. So give a rule that you change a name of your own, or write your limits down before you update. What you added yourself is left
alone.

A pack for your own use is a [YAML file](../README.md#templates-as-yaml): set up one workspace, press **Export YAML** on the page
**Workspaces**, and apply it to the next.
