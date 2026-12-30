# Flows, calculations, automations and reports

Five tools work on readings after they arrive:

| You want | Use |
| --- | --- |
| an average, sum or highest value per hour or day, for one device or a group | a **flow** |
| a new value from a formula, such as a dew point or a level of warning | a **calculation** |
| something to happen: a command, an email, a webhook | an **automation** |
| to hear when a limit is crossed | an [alarm rule](alarms.md) |
| a summary by email every day, week or month | a **report** |

## See how it fits together

**Flows** opens a map of everything: devices on the left, then what is worked out from them, then where it goes. Click a box to
follow its lines. **List** shows the same as a table.

![The map of flows, from devices to alarms and dashboards](images/flows-map.png)

Press **New…** to add a flow, a calculation, an automation or an alarm rule.

## Build a flow

![The flow builder: the power of three meters, averaged per hour](images/flow-builder.png)

1. **Devices:** which ones, by label, such as `kind=energy-meter`.
2. **Reading:** the stream, such as `power_w`.
3. **Work out:** the period, and what to work out: average, sum, lowest, highest, the use of a counter, and more. Group the
   devices to get one result per site.
4. **Spot anomalies,** if you like: values that are unusual for the time of day.
5. **Result:** the name of the new stream.

The preview runs on readings you already have. The result is a stream like any other, for dashboards, alarms and more flows.

## Write a calculation

![A calculation](images/calculation-form.png)

A calculation is one formula that runs on each new value and writes a stream. Test it on a device before you save. The
[reference](../README.md#calculations) lists the functions and the ready-made kinds, such as levels and geofences.
One kind checks whether readings can be trusted; see [Data quality](data-quality.md).

## Let something happen

![An automation](images/automation-form.png)

An automation has a condition and steps: send a command, call a webhook, send an email, wait, or decide between two ways. It
runs when the condition starts to hold, not at every reading.

For anything that people on a road or in a plant will notice, let it **ask first**. The command then waits on the **Approvals** page
until somebody says yes. See [Decide what goes up](highway-corridor.md#decide-what-goes-up) for how that looks, and
[Automations](../README.md#automations) for how to write it.

## Send reports

Open **Reports** and press **New report**: which devices, which streams, every day, week or month, at what time, and to whom.
**Preview** shows it now, **PDF** downloads it, **Send now** emails it at once and **Pause** stops it.
For the figures of a contract, see [Data delivery and uptime](data-delivery.md).

<img src="images/report.png" width="560" alt="The first page of a report as a PDF">
