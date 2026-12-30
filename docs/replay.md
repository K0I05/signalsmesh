# Replay: go back to any moment

The morning after a flood, a power cut or a crash, everyone asks the same: what did it look like at two, who knew, and what was done? **Replay**
puts the whole map back to that moment, with the alarms, the equipment and the systems as they were, and plays it forward.

![The map at the moment when the water reached a road, with the alarms on the line above it](images/replay.png)

The places in these pictures are made up.

## Go back

1. Open **Replay** in the menu, or press **Replay** on the Overview.
2. It starts at the last serious alarm of the last 24 hours. The list at the top right chooses how much time is on the line, from 1 hour to 30 days.
   **Go to** takes any date and time, and **Earlier** and **Later** move the line.
3. Click or drag on the line. The map, the counts and the list beside it change to that moment.
4. Press **Play** to watch it go on, from 1 minute to 1 hour in each second. **⏮** and **⏭** go to the alarm or incident before and after.

On the line, each bar is an alarm from when it was raised until it was cleared: red ones are major or critical, orange ones less severe, grey ones information. Incidents are white, or
black in the light theme. Where many were open at once, the most severe are drawn. With the keyboard, the arrow keys move by one step of the speed, Page up and Page down by ten.

There are shorter ways in:

- an alarm: click on its time on the [Alarms](alarms.md) page,
- an [incident](highway-corridor.md#work-on-an-incident): press **Replay** on its page,
- a high water of the past: **Replay** beside it on the page of the [place](floods.md).

**The address of the page holds the moment.** Send it to a colleague, or put it into the report of the incident.

## See what it was like

| Where | What it shows |
| --- | --- |
| **Map** | everything where it was, vehicles too, in the colour it had |
| **Relationships** | what fed, measured, controlled and served what on that day, with the alarms of then |
| **Floors** | the rooms of a [building](buildings.md) with their temperatures then |
| **Needed attention** | what waited for somebody: systems, devices, open incidents, messages that nobody had approved yet |
| **What happened** | the [operator log](alarms.md#the-operator-log) up to that moment, newest first. Click on a line to go there |
| **Systems** | each system with the state it had |

![A device as it was, with its alarm and its readings before and after](images/replay-device.png)

Click on a system, a device or an asset to see its readings then, the alarms that were open, the last picture of a camera, and
[what depended on it](relationships.md). Click on a reading for its course over the time on the line.

Nothing can be changed or sent from here. **As it is now** opens the page of today.

## What is as it was, and what is not

- **As it was:** readings, places that devices sent, alarms and who had acknowledged them, incidents, waiting approvals, relationships with their dates, and
  the log.
- **As it is today:** names, labels, places that people set, how systems and rooms are set up, the title and severity of an incident. SignalsMesh keeps
  only their present state. What was added later is left out, unless it brought its earlier readings with it.
- **Not kept at all:** devices that were deleted since, and whether an alarm was [shelved](alarms.md#work-with-an-alarm) then. It shows as open.
- **Not on this map:** the weather radar, official weather alerts, work zones and incidents that others share with you.
- An incident that was closed and opened again shows as open for the whole time.

A reading that came in late, after a connection was down, counts for the time at which it was measured. So replay can show more than people
could see that night. The operator log says when an alarm really went out.

**What others share with you** you see as far back as they share it.

## Try it without a flood

`smctl city-sim` plays a small town with a brook. See [Floods](floods.md#try-it-without-a-brook) for how to start it, wait until the water was on the road,
and open **Replay**.
