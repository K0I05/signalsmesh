# The ideas behind it

What the words mean, and which tool is for which job. Ten minutes here save a lot of clicking later.

## From a reading to an action

1. A **device** sends readings. Each name in a message, such as `temperature`, becomes a **stream**.
2. **Quality checks** mark readings that cannot be right.
3. **Flows** and **calculations** turn streams into new streams: an hourly average, a dew point, a level of warning.
4. **Alarm rules** watch streams and tell people. **Automations** do something.
5. **Dashboards**, the **map** and **reports** show it.

What steps 2 and 3 write are streams like any other. So an alarm can watch an average, and a flow can add up what a calculation made.

## The words

| Word | Means |
| --- | --- |
| Workspace | the home of devices, dashboards and rules. It can be inside another one |
| Device | anything that sends readings or takes commands |
| Stream | one kind of reading of one device, over time |
| Attribute | a fact that rarely changes, such as a position or a serial number |
| Label | a pair such as `kind=freezer`, by which rules and dashboards find devices |
| Device type | which streams and commands a kind of device has, with units |
| Connection profile | how all devices of a type are connected |
| Asset | something that is not a device: a road, a building, a tank, an event |
| System | several devices that do one job, such as one wind warning, seen as one thing |
| Relationship | what feeds, measures, controls, serves or contains what |
| Edge node | a computer beside the equipment that reads it and passes the data on, with the program `smedge` |
| Integration | an address to which another service sends its data |
| Command | an order to a device. It runs out if the device does not collect it in time |
| Approval | a command that waits for a person's yes |
| Incident | something that people work on together, with a plan, tasks and a log |
| Share | a look at your devices for another workspace, without a copy |

## Labels, types, systems, relationships or workspaces?

All five put devices in groups, for different reasons:

| The question | Use |
| --- | --- |
| Which devices does this rule or dashboard cover? | **labels** |
| What can this kind of device do, and how is it connected? | a **device type** |
| Which devices do one job, and how is that job doing? | a **system** |
| If this stops, what else is in trouble? | **relationships** |
| Who may see and change it? | **workspaces** |

Start with labels. They are what everything else goes by, and a new device with the right labels is covered from its first reading.
Don't make a workspace for each site if the same people look after all sites: a label `site=` does that with less work.

## Flow, calculation, alarm rule or automation?

| | Looks at | Gives |
| --- | --- | --- |
| **Flow** | many readings over a time, of one device or a group | one value for each hour, day or month |
| **Calculation** | the newest values | a new value at once |
| **Alarm rule** | one stream against a limit, for a time | an open alarm, and a message to people |
| **Automation** | a condition | commands, emails, web requests, one after another |

If a person should hear of it, use an alarm rule: it can be acknowledged, shelved and found again. If equipment should act, use an
automation.

## Good habits

- **Choose a few labels early,** such as `kind` and `site`, and write them the same everywhere.
- **Give every alarm something to do.** If nobody would act on it, it belongs on a dashboard.
- **Let limits hold for a while.** Most false alarms last seconds.
- **Watch for silence too.** A broken sensor raises no other alarm.
- **Let new automatic actions ask first,** until you have seen them right a few times.
- **Try things on past readings.** Alarm rules, flows, calculations and warnings all show what they would have done.
- **Don't let anything that protects people depend on a network.** SignalsMesh does not replace a PLC's own logic or a safety system.
