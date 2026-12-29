# Dashboards

![A dashboard for a warehouse and a shop](images/food-dashboard.png)

## Make one

Open **Dashboards** and press **New dashboard**. There are two ways to start:

- **One page for many devices:** one page that shows whichever device or site you pick at its top. Use this instead of making a
  dashboard for each device.
- **An empty page:** add the tiles yourself.

The [starter packs](../README.md#starter-packs) bring finished ones that you can change.

## Edit it

Press **Edit**. Add tiles, drag them by their title, and pull a corner to resize them. Click a tile to change what it shows.
**Save** keeps the changes for everyone, **Cancel** drops them.

![A dashboard being edited, with the settings of one tile](images/dashboard-edit.png)

| Tile | Shows |
| --- | --- |
| Values | the newest value, with a small chart or a comparison with yesterday or last week |
| Chart | lines, bars and more over time, with limit lines |
| Gauge | one value between two ends, with colours |
| Status | a coloured lamp for each device |
| Table | a row for each device |
| Map | devices and assets where they are |
| Camera | the newest picture or live video |
| Controls | switches, sliders and buttons that send commands |
| Control loop | a loop of a PLC: measured value, setpoint, output, automatic or manual, with a trend |
| Alarms, Approvals, Incidents | what is open now |
| Diagram | your own drawing with live values |
| Text | notes and links |

Tips:

- **Choose devices by label,** such as `kind=energy-meter`, and new ones show up by themselves.
- **A picker** lets people choose a site or device at the top of the page, and the tiles follow.
- **Readings are old after** a time you set. Old values are then shown as old, so that nobody trusts a number from last week.
- **More pages** in one dashboard keep each one short.
- **The data of a tile** can be downloaded as CSV.

## Draw a diagram

A **Diagram** tile holds a drawing of a plant or a process. Press **Open the drawing board** in its settings, drag in tanks, pumps
and valves, and click a shape to say which stream it follows. A tank then fills with its level and a pump turns while it runs.

![The drawing board with a tank, a compressor and a vessel](images/board.png)

Press **Use drawing** and then save the dashboard. You can also bring an SVG file from another program.

## Show it to others

**Everyone in the workspace** sees its dashboards already. For other workspaces, see [Sharing](sharing.md).

**Anyone, without an account:** an admin presses **Share** and makes a public link, with an end date if you like.

![Public links of a dashboard](images/public-links.png)

Visitors see what the tiles show and nothing more. They cannot send commands, and get new values once a minute. **Revoke**
stops a link at once. While a dashboard has a link, only admins can change it, because what its tiles show is public.
