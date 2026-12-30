# How do I …?

Short answers, each with a link to the guide that shows it. Inside SignalsMesh, **Help and guides** in the menu searches all of
them, and **?** on a page opens the guide about that page.

## Devices and data

| I want to | Do this |
| --- | --- |
| add one device | **Devices**, **Add device**. Copy its token at once, it is shown only then. [Getting started](getting-started.md#4-add-a-device) |
| add hundreds | import a [CSV file](devices.md#many-devices-at-once) |
| see what to enter in my device | its tab **Connection** has the server, port, topics and an example. [How a device connects](devices.md#how-a-device-connects) |
| replace a lost token | the tab **Connection**, **Make a new token**. The old one stops working right away |
| connect a PLC, a meter or roadside equipment | an [edge node](devices.md#the-edge-node) next to it |
| connect LoRaWAN sensors | [LoRaWAN](lorawan.md) |
| bring in data of another service | an [integration](devices.md#integrations), or [public stations](public-stations.md) |
| change the settings of many devices together | a [connection profile](devices.md#connection-profiles) |
| find a device again | press **Ctrl K** and type part of its name |
| know whether to believe a reading | [quality checks](data-quality.md) |

## Seeing it

| I want to | Do this |
| --- | --- |
| see where something is wrong | the [map](systems.md#read-the-map) on **Overview** |
| see what it was like last night | [Replay](replay.md) |
| put a device on the map | give it the server attributes `latitude` and `longitude`. [Attributes](devices.md#attributes) |
| have one page for many devices | a dashboard with a [picker](dashboards.md#make-one) |
| see how often it was icy, or how strong the wind was | [category bars](dashboards.md#see-how-long-each-category-lasted) |
| draw my plant | a [diagram](dashboards.md#draw-a-diagram) |
| show a dashboard to somebody without an account | a [public link](dashboards.md#show-it-to-others) |
| get the numbers into a spreadsheet | download the data of a tile as CSV, or send a [report](processing.md#send-reports) |

## Alarms and messages

| I want to | Do this |
| --- | --- |
| hear when a limit is crossed | an [alarm rule](alarms.md#make-a-rule) |
| hear when a device stops sending | an alarm rule that waits for a reading that stops coming (**silent**) |
| be texted or called, until somebody answers | a [call list](alarm-calls.md#make-a-call-list) |
| have fewer false alarms | a longer time in **For**. The preview shows what would have been raised. [Alarms](alarms.md#make-a-rule) |
| silence a known fault | **Shelve…**, with a reason. [Work with an alarm](alarms.md#work-with-an-alarm) |
| know which of ten alarms is the cause | [relationships](relationships.md#alarms) |
| have something done by itself | an [automation](processing.md#let-something-happen) |
| have a person agree first | let the automation **ask first**. [Decide what goes up](highway-corridor.md#decide-what-goes-up) |
| tell the next shift something | **Hand over** in the [operator log](alarms.md#the-operator-log) |

## Numbers

| I want to | Do this |
| --- | --- |
| get an average, a total or a maximum per hour or day | a [flow](processing.md#build-a-flow) |
| work out a new value from others | a [calculation](processing.md#write-a-calculation) |
| read a 4-20 mA signal in its own unit | [Measurement](measurement.md#a-4-20-ma-signal) |
| prove what was delivered under a contract | a [delivery report](data-delivery.md) |

## Roads, fields and weather

| I want to | Do this |
| --- | --- |
| warn drivers of ice, fog or wind | [Warnings you set up yourself](warnings.md), [High wind warnings](high-wind.md) |
| know which road freezes first | the [road forecast for a network](road-network.md) |
| know when to plow and salt | [Winter maintenance](winter-maintenance.md) |
| know when a brook gets onto the road, and warn drivers | [Floods](floods.md) |
| see where there is room to park, and when a street is usually full | [Parking](parking.md) |
| empty only the waste bins that need it | [Waste bins](waste-bins.md) |
| know which field gets frost tonight | [Fields and frost](fields-and-frost.md) |
| know when to water a field, and do it | [Irrigation](irrigation.md) |
| be called when a fan in the barn stops | [Livestock barns](barns.md) |
| see rain and snow coming | the [weather radar](weather-radar.md) |
| act on official warnings | [Weather alerts](weather-alerts.md) |

## Buildings

| I want to | Do this |
| --- | --- |
| find heating or ventilation that runs while nobody is there | [Buildings](buildings.md) |
| know what a building's energy costs, and whether that is more than usual | [Is it more than usual?](buildings.md#is-it-more-than-usual) |
| see what an alarm in a building affects | [Relationships](relationships.md) |

## People and the server

| I want to | Do this |
| --- | --- |
| let a colleague in | **Workspaces**, **Members**, with the lowest role that does. [Roles](sharing.md#people-and-what-they-may-do) |
| show some devices to another organization | [share them](sharing.md#share-with-another-organization). They stay yours |
| keep two customers apart | a workspace for each, side by side and not inside each other. [Workspaces](sharing.md#workspaces) |
| back up, restore or update the server | [Running a server](administration.md) |
| write a program that uses the data | the [API](../README.md#api), with an API token from **Your account** |
