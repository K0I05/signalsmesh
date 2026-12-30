# Weather alerts: official warnings on your roads

Government weather services warn of freezing rain, snow, wind and more. The server can read these alerts, show them on the map, and tell
which of your roads and devices they touch. Each workspace chooses what counts and what happens then.

![The Overview map with the areas of two alerts over a road](images/weather-alerts-map.png)

The places and alerts in these pictures are made up.

## What you need

- A way out from the server to `api.weather.gc.ca` (Canada) or `api.weather.gov` (United States). Browsers need none.
- Roads as assets with a line ([how to draw one](highway-corridor.md)), or devices with a position.
- The role editor on the workspace, to change its settings.

## Switch it on

Open **Weather alerts** and the tab **Settings**.

![The settings](images/weather-settings.png)

1. Tick **Show official weather alerts** and choose the **Source**: Environment and Climate Change Canada, the US National Weather Service,
   or both.
2. Choose your provinces or states under **Areas**, the **Kinds** that matter, and the lowest level under **From**.
3. Choose what alerts do, see below.
4. Press **See what it would do now**. It counts the alerts, alarms and emails without saving anything.
5. Press **Save**. The first alerts come in about a minute.

Workspaces inside this one go by the same settings, unless they have their own.

The services do not use the same words, so there are four levels to compare them by:

| Level | Canada | United States |
| --- | --- | --- |
| Extreme | red | Extreme |
| Severe | orange | Severe |
| Moderate | yellow, or a warning without a colour | Moderate |
| Minor | anything else | Minor or unknown |

What the issuer calls it is always shown next to the level.

## Read them

![The alerts in force and the places that they touch](images/weather-alerts.png)

Press an alert for its full text. It is always the text of the issuer, with its name, and in Canada in English and French. Nothing is
shortened or reworded.

![The official text of an alert](images/weather-alert-text.png)

The same is in the tab **Weather alerts** of each road and device. For a map on a dashboard, tick **Official weather alerts** in the
settings of its tile; a public link to that dashboard shows them too.

## What an alert can do

The map and the list look at all places. The rest happens only for the places you choose, assets at first. Labels narrow them down.

| | |
| --- | --- |
| **Alarm** | One at each place, from the level you choose. It ends with the alert. The full text is one click away on the Alarms page |
| **Email** | One for each alert, with the official text and your places. Another one follows only if it gets worse, reaches more of your places or, if you want, is over |
| **Sign message** | Proposed for the signs of the road, and an operator approves it first |

Alerts are often issued many hours before the weather comes. With **Wait until the weather begins**, they act only then.

### Messages on signs

1. Install the starter pack **Weather alert signs**.
2. Give a road and its signs the same label, such as `site=route-900`. The road also needs `kind=road-segment`, the signs
   `kind=message-sign`.
3. Under **Systems**, make the systems from the template **Weather alert signs**, and switch the warning on for each. Start with
   **Only watching** if you want to see first what it would do.

![Two messages that wait for approval](images/weather-alert-sign.png)

The words on the signs are ours, not those of the weather service. Read them, and change them under **Systems** to what your rules allow. If
other [warnings](warnings.md) use the same signs, look at which one should win.

## How far to trust it

- The issuer decides what is official. Every page names it, and links to its own site.
- The server asks once a minute. That is quick enough for snow, but do not rely on it alone for a tornado.
- If a service does not answer, its last alerts stay until their own end. After 10 minutes the pages and the map say that some may be
  missing.
- For the United States, the server first has to learn the shape of each forecast area. For one state that takes seconds, for the whole
  country some minutes. The pages say when some are still missing.
- An alert covers a whole area. That it touches your road does not mean that the weather does.
- The kind, such as ice or wind, is found by the words in the name of the alert. Anything not recognized is under **Anything else**.
- Outlines are kept to about 200 m. Add a kilometre or more under **Also up to** if a road runs along a border.

All settings are under [Weather alerts](../README.md#weather-alerts) in the reference.
