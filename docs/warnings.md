# Warnings you set up yourself

No two warning systems are the same. One warns of ice with four signs, another of high water with beacons, a third of fog with a
camera. Here a warning belongs to a [system](systems.md), and you decide in the app:

- **what it looks at:** readings of any equipment of the system,
- **when it warns:** up to six levels, each with its own conditions and times,
- **what it does:** its own words for each sign, beacons, cameras, pictures, emails and any other command.

![The page of a road condition warning with its level, readings and messages that wait for a yes](images/warning-system.png)

This guide uses a road condition warning: four message signs, a weather station with a camera and a present weather and visibility
sensor, and a traffic camera. The place, Alder Pass, is made up, and it was tried with simulators only.

## Set up the example

1. Install the starter pack **Road condition warning** in your workspace.

2. Give all equipment of the site the same label, such as `site=alder-pass`, and these:

   | Equipment | Labels |
   | --- | --- |
   | signs far ahead of the site | `kind=message-sign`, `sign=ahead` |
   | signs close to it | `kind=message-sign`, `sign=near` |
   | weather station | `kind=road-weather` |
   | visibility sensor, only if it stands alone | `kind=visibility-sensor` |
   | traffic camera | `kind=camera`, `camera=traffic` |
   | camera at the station | `kind=camera`, `camera=station` |
   | the road, an asset | `kind=road-segment` |

   A [CSV import](devices.md#many-devices-at-once) does it in one go.

3. Connect the equipment. [`deploy/edge/road-condition.example.yaml`](../deploy/edge/road-condition.example.yaml) shows how an edge node does it, with
   simulators to try it. You can also [set it up in the app](devices.md#set-it-up-in-the-app).
   Signs must be allowed to be written to.

   A weather station with NTCIP 1204 also sends `visibility` and `precipitation_type`, if it has a sensor for them, such as a Campbell
   Scientific CS125. Nothing else is needed then.

   A sensor that **stands alone** is a device of its own. The edge node reads a CS125 [directly](devices.md#visibility-sensors); any other can send
   `visibility` in metres and `precipitation_type` over MQTT or HTTP. Then choose the part *Separate visibility sensor* for the inputs *Visibility*
   and *Precipitation*, under [What it looks at](#1-what-it-looks-at).

4. Open **Systems**, the tab **Templates**, press **Make systems** and choose the label `site`.

5. Open the new system. Next to **Warning**, choose **Only watching**. It then shows which level it would have, and sends nothing.

6. When you agree with what it says, choose **On**.

Don't use the pack together with *Highway corridor* for the same signs: both would send them messages.

## What the page shows

At the top is the level. Below it are the readings that count, and for each level which conditions are met. A level that is about to
start or to end says when.

**What it does** has every response with its equipment. Those of the present level are marked.

Messages, beacons, camera turns and other commands **ask first**: they wait on this page and under **Approvals** until someone agrees.
Choose **Automatic** for one, or **All automatic**, to have them go by themselves. Pictures and emails never ask.

![The signs as they would look, waiting for a yes](images/warning-approvals.png)

When the level changes, messages of the old level are replaced, and a question that nobody answered is withdrawn. When the warning
ends, signs go blank and beacons dark, if they still show what the warning put there.

**Set by hand** gives the system a level for up to 24 hours, whatever the readings say, for example when a camera shows that the road is
clear. **Let the readings decide** ends that. The one who does it needs the permission to command every device of the warning.

## Change the warning

Press **Set up** on the system's page. **As in the template** follows the template, and a change there changes all its systems.
**Its own** is only for this system. To change the template, open **Systems**, **Templates**, **Edit**.

### 1. What it looks at

![The inputs of the warning](images/warning-tab1.png)

Each input is one value with a name, from one part of the system. Under **Several devices, old and missing readings** you choose:

- the newest reading, or the average, highest, lowest, middle, total or change of a period such as 10 minutes,
- the highest, lowest, average, middle or total of several devices, or only some of them,
- how old a reading may be, and how many devices must have one,
- what happens without a reading: the condition stays as it was for a while (15 minutes to start with), counts as met, or as not met,
- whether readings that the [quality checks](data-quality.md) doubt count. Bad ones never do.

### 2. When it warns

![Levels with their conditions and times](images/warning-tab2.png)

Order the levels from the least to the most severe. If several are met, the most severe one counts.

- A level is met when **one** of its groups is. In a group **all** conditions must be true, or as many as you say, such as 2 of 3.
- *is below 500 m and goes on until above 650* keeps a level from going on and off around its limit.
- **Starts after** is how long it must be met first, **Ends after** how long it must no longer be met.
- A condition can also be a formula, such as `surface - dew_point < 1 && hour >= 18`.

### 3. What it does

![Messages for the signs at each level](images/warning-tab3.png)

A response is for one part, some of its devices, or those with a label. So each sign can have its own words.

| Do this | Notes |
| --- | --- |
| Show a message on signs | An empty line starts another page. `{{visibility}}` puts in a reading, `{{round(visibility / 10) * 10}}` rounds it |
| Flash beacons | For [beacons](../README.md#edge-node-plcs-modbus-dnp3-opc-ua-and-bacnet) that the edge node switches |
| Turn cameras to a saved position | And to another one afterwards, if you like. The name must be the one that the camera uses |
| Take a picture | Once, or again every so many minutes |
| Send another command | Any command, with its values, and what takes it back |
| Send an email | Once when the level starts, or again and again |

A message has a **priority** from 1 to 127. It starts at 80 for an advisory and 90 for a warning. What people write by hand has 128, so
the warning does not replace it.

### Try it first

![Trying the warning with present and past readings](images/warning-try.png)

**Try it**, at the bottom, works out the level and draws the signs without sending or saving anything. Type other values to see what
would happen, such as a visibility of 150 m. It also goes through up to 7 past days and lists when it would have warned. Do that
after each change.

## Build another kind of warning

1. Open **Systems**, **Templates**, **Add template**, or **Add system** for only one.
2. Add its parts, each with the labels of its equipment: for a flooded underpass, a water level sensor, two signs and beacons.
3. Turn on its warning, and go through the three steps above.
4. Save, make the system, and start with **Only watching**.

## When something fails

| What happens | The warning |
| --- | --- |
| A reading is missing | keeps what it last knew for the time you chose, and the map shows that a reading is missing |
| A sign does not take its message | tries again after 5 minutes if it is automatic |
| The server stops | signs go blank when the minutes of their message are up (60 to start with) |
| The server was away for long | starts again from the readings of now, and does not warn because of old ones |

The server works all of this out. A warning that must go on without it is one that the edge node runs itself, such as the
[high wind warning](high-wind.md).

## Before you use it on a real road

- The limits, times, words and priorities of the pack are only where it starts. Ask who runs the road to decide on them.
- Leave it on **Only watching** for some weeks and compare it with what the cameras show.
- Set messages to automatic last, one at a time.

All fields are under [Warnings of a system](../README.md#warnings-of-a-system) in the reference.
