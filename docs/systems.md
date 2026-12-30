# The map and systems

With a handful of devices a dashboard is enough. With hundreds, start from the map: it shows where something is wrong, and a
**system** puts the devices that do one job together, so that a wind warning with nine devices is one thing to look at.

![The Overview page with a map of two systems and what needs attention](images/overview.png)

## Read the map

The **Overview** page opens on the map. Every device and asset with a position is on it, and every system.

| Mark | Means |
| --- | --- |
| a square with a pointer | a system |
| a dot | a device or an asset at a point |
| a line | an asset with a line, such as a stretch of road |
| a ring with a number | several that are close together. The ring shows how many of them are in which state. Click it to zoom in |

| State | When |
| --- | --- |
| **Urgent** | a critical or major alarm is open, or a warning is in effect |
| **Needs a look** | a smaller alarm, an advisory, or part of a system has gone quiet |
| **Quiet** | nothing came in for over an hour, or for longer than its label `quiet_after` says |
| **No data yet** | it never sent anything |
| **OK** | none of these |

**Needs attention**, beside the map, lists what someone should look at, the most urgent first: systems and devices, incidents
that are open and messages that wait for a yes. A system stands for its devices, so one storm is one line. Click a line to go
there.

From far away you see only the systems. Their devices come up as you zoom in.

Something is missing? Give it the server attributes `latitude` and `longitude` on its [Attributes](devices.md#attributes) tab, or have it
send them. The page says how many have no position.

Is one far away from where it stands? Some equipment reports a wrong position. The attributes you set count before it.

**Summary** at the top right has counts, open alarms and dashboards instead of the map. Your browser remembers which one you use.

## Show only a part

- Click a state above the map, such as **Urgent**, to see only that. Click it again to see the rest.
- The lists at the top show one kind of system or device, or one value of a label, such as one region.
- Type part of a name.

**Save view** keeps the filters and the place on the map under a name, for yourself or for everyone in the workspace. A view can also
be what the page opens on.

The address of the page has the filters in it, so you can bookmark it or send it to a colleague.

## One system

Click a system to see it beside the map, or press **Full page**.

![A wind warning with its state, limit, stations, signs and beacons](images/system.png)

At the top is its state, then the open alarms, the limits you can change, and each part with its readings. Click a device to open it.
**What happened** lists alarms, commands and messages of all its equipment.

A limit is changed in one place for the whole system. It asks before it sends anything.

## Set up systems

The starter packs **Road condition warning**, **High wind warning** and **Highway corridor** bring a template each. If you installed one before it had a template,
install it again: your devices stay as they are, but limits you changed on the pack's own rules go back to its own.

**Many at once.** Give all equipment of a site the same label, such as `site=km-12`. A [CSV import](devices.md#many-devices-at-once) does
that in one go. Then:

1. Open **Systems**, the tab **Templates**, and press **Make systems**.
2. Choose the label that tells the sites apart. Each value becomes a system, with the equipment that has it.
3. Choose how they are called and press **Add systems**.

![Making a system for each site from a template](images/system-sites.png)

A device that gets the label later joins its system by itself. A change to the template changes all its systems.

**One at a time.** Press **Add system** and pick a template or describe it yourself. Take all equipment of the workspace, all with a
label, or pick it by hand.

## Have a system warn

A system can work out a warning from its readings and put messages on signs, flash beacons or turn cameras. You choose the readings, the
levels and the words. [Warnings you set up yourself](warnings.md) shows how.

## Make your own template

**Templates**, **Add template**. It says:

- **Parts:** the sorts of equipment, each found by its labels, and which readings to show. A part without labels takes what is left.
  Tick **show the state of the system** for assets such as the road that a warning is for.
- **State:** a reading that tells how the system is doing and what its values mean, such as `wind_state` *is* `high_wind`: say "High
  wind", a warning. Alarms and quiet devices count without this.
- **Limits:** numbers that people may set for a whole part, such as a wind speed.

![The template of a high wind warning](images/system-template.png)

Everything is also in the YAML that a workspace [exports](../README.md#templates-as-yaml). All fields are under
[The map and systems](../README.md#the-map-and-systems) in the reference.
