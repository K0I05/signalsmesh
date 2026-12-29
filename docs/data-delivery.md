# Data delivery and uptime for a contract

A contract for road weather stations, counters or other equipment often says how much of the data must arrive, and how long
devices and the data feed must work. This report works that out each month and sends it by itself.

![A month of eight weather stations, two of them below a target](images/delivery-preview.png)

The places and readings in these pictures are made up.

## What the figures mean

| Figure | The question | What lowers it |
| --- | --- | --- |
| **Data delivery** | Of the data that should have come, how much did? | what never came |
| **Device uptime** | How much of the time did the device work? | silence that lasts longer than *Down after* |
| **Data feed** | How much of the time did its data arrive in time? | the same, and data that arrives later than *Late after* |

The difference shows when a link breaks. If the edge node at the road keeps the readings and sends them once the link is back,
nothing is missing and the device worked all along, but the feed was down. In the picture that happened at Harbour Hill:
delivery and uptime are 100 %, the feed is not.

## Set it up

1. Open **Reports**, press **New report** and choose *data delivery and uptime*.
2. Give the **labels** of the devices that the contract covers.
3. **A device sends every**: how often a value is due by the contract, such as `10m`. If some devices differ, give those the label
   `report_every`, such as `report_every=5m`. Left blank, it is estimated from the data, which is fine for a first look and not for a contract.
4. Fill in **Down after** and **Late after** if the contract says something about them.
5. Fill in the **targets**. What is below one shows in red and is named in the email.
6. Leave **Report every** on *month*. It is sent on the 1st and covers the month before, by the calendar of the time zone you choose.

   ![The form of a report on data delivery and uptime](images/delivery-form.png)

The report counts **messages**, each with all that a device measured at that time. If the contract counts **data points**, one for each
sensor, name the streams, or type `*` for every stream that a device sends. Each then gets a line of its own and must come every time.

## Look before the month is over

Press **Preview** and pick *This month so far*. There is still time to repair what is below its target then.

## What is sent

- A **PDF** to file, with the totals, a chart by day, every device and the outages.
- Three **CSV** files: the devices, all outages with start and end, and every day.

<img src="images/delivery-report.png" width="560" alt="The first page of the report as a PDF">

## Good to know

- An outage says *No data from the device* or *Data came late*. The first can also be the edge node or its power: nothing was recorded, so
  the server cannot tell which.
- Planned maintenance is not taken out of the figures. The CSV with the outages lets you do that by hand.
- A reading that the [quality checks](data-quality.md) mark as bad still counts as delivered.
- How late data was is recorded from the update that brought this report on. The report says so when it covers a time before that.

The [README](../README.md#data-delivery-and-uptime) has every detail of how it counts.
