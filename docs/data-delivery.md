# Data delivery and uptime for a contract

A contract for road weather stations, counters or other equipment often says how much of the data must arrive, and how long
devices and the data feed must work. This report works that out each month and sends it by itself.

![A month of eight weather stations, two of them below a target](images/delivery-preview.png)

The places and readings in these pictures are made up.

## What the figures mean

| Figure | The question | What lowers it |
| --- | --- | --- |
| **Messages delivered** | Of the messages that should have come, how many did? | what never came |
| **Readings delivered** | Of the sensor readings that should have been in them, how many were? | the same, and a sensor that is missing from a message |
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

The report counts **messages**, each with all that a device measured at that time, and the **sensor readings** in them. The delivery
target is for both. Every sensor that a device sends must then be in every message. If some are not in the contract, or only sent
now and then, name those that count under **Count only these sensors**. Each then also gets a line of its own.

## Look before the month is over

Press **Preview** and pick *This month so far*. There is still time to repair what is below its target then.

## Every success and failure

Under the devices, **What failed** lists each stretch in which data did not come as it should, the newest first, with the reason:

![The list of what failed, with the time, the number of messages and the reason](images/delivery-failures.png)

| Reason | Means |
| --- | --- |
| *The edge node could not read the device: ...* | the edge node worked, the device did not answer or answered with an error |
| *The edge node could not read all of the device: ...* | some of its sensors are missing for that reason |
| *Refused by the server: ...* | the data came, but broke a rule of the device type, had a wrong clock or passed the daily quota |
| *Nothing came from the device* | nobody knows more: the device, its power or the link was down, or the edge node itself |
| *Not in what the device sent* | the message came without that sensor |
| *Came late* | it arrived later than *Late after* |

**Full log (CSV)** has a line for every message that was due in the period, the good ones too: when it was due, measured and arrived,
how many readings it should have and had, which are missing or marked bad, and why. All figures of the report are counted from this
log, so they can be checked against it. A month of 8 stations that send every 10 minutes is about 35,000 lines.

## What is sent

- A **PDF** to file, with the totals, a chart by day, every device, why messages are missing, and the outages.
- Four **CSV** files: the devices, all outages with start and end, what failed and why, and every day. The full log can be large, so it
  is not sent. Download it from the preview.

<img src="images/delivery-report.png" width="560" alt="The first page of the report as a PDF">

## Good to know

- An outage says *No data from the device* or *Data came late*. The first can also be the edge node or its power: nothing was recorded, so
  the server cannot tell which.
- A device that is new and has sent fewer than 10 messages is left out of the totals, unless you set how often it should send.
- [Public stations](public-stations.md) are always published some time after they measure. Only what takes longer than it usually does
  is late for them. For a device of your own that sends with a delay, set the label `late_after`, such as `late_after=30m`.
- Planned maintenance is not taken out of the figures. The CSV with the outages lets you do that by hand.
- A reading that the [quality checks](data-quality.md) mark as bad still counts as delivered. The report says how many there were, and the log which.
- Why data failed is recorded from the update that brought the log on, and by edge nodes once `smedge` is updated too. Before that, the
  reason is *Nothing came from the device*.
- How late data was is recorded from the update that brought this report on. The report says so when it covers a time before that.

The [reference](../README.md#data-delivery-and-uptime) has every detail of how it counts.
