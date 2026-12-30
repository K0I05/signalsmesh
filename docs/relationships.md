# Relationships: what a failure affects, and which alarm explains the others

A brine pump in an arena stops. Twenty minutes later the ice is too warm, and tonight's public skating is at risk. Three facts, and
without more knowledge three lines in a list. Say once how things hang together, and SignalsMesh reads them as one story: the alarm of the
pump names the ice pad and the skating, and the alarm for warm ice stands below it.

![The arena as a diagram. The brine pump has an alarm, and the ice pad and the public skating behind it are marked](images/relations-diagram.png)

The arena in these pictures is made up. You can [play it yourself](#try-it-without-an-arena).

## Five kinds

| | Example | Trouble goes along |
|---|---|---|
| **contains** | a building its floors, a room its devices | no |
| **feeds** | a pump an ice pad, a switchboard a pump. It can say what flows: power, water, air, cooling, heat, gas, fuel or data | yes |
| **measures** | a sensor a room | the alarm of a sensor is about what it measures |
| **controls** | a controller a valve | yes |
| **serves** | an ice pad tonight's public skating, a fan a barn | yes |

Both ends are a device or an asset. Things without electronics, such as an ice pad, a room or an event, are **assets**: add them under
**Assets** first.

## Say how things hang together

Open **Relationships** in the menu, or the tab **Relationships** of a device or asset. You need the role editor in the workspaces of both
ends.

![The form for a new relationship, which reads it back as a sentence](images/relations-add.png)

- **Add relationship** asks for the two ends and the kind, and reads it back as a sentence. **Add and go on** keeps the form open.
- **Suggestions** are guesses from labels such as `room=plant-room` or `feeds=ice-pad`, from names that begin with the name of something
  else (`AHU 1 supply temperature` is likely about `AHU 1`), and from the stations of your fields. Nothing counts until you press **Add**.
  What you turn down does not come back.
- **List** has **Import** and **Export** as a CSV table, for a whole building at once. The import first says what it would do, and adds all
  of it or nothing.

A relationship can hold **only for some time**: a rented generator for a week, or an event for an evening. When something is replaced,
**End** the relationship instead of deleting it. The past keeps it. **Delete** is for mistakes.

## See what is at risk

Click a box in the **Diagram**. What depends on it is marked, and listed under **If it stops**. If something else feeds the same, such as
a second pump that also gives cooling, the list says so. The page of each device and asset shows the same in its tab **Relationships**.

**Places** shows what is where, from a building down to the devices in a room, with the worst open alarm in each.

## Alarms

![Two open alarms. The one for warm ice stands below the one of the pump that likely explains it](images/relations-alarms.png)

- An alarm says what it **affects**.
- If another open alarm further up explains it, it stands below that one and says **likely because of**. The emails and webhooks of the
  rule say both too.
- **No alarm is ever hidden**, silenced or counted less because of this. It is a guess from how things hang together, and people still
  hear of every alarm.

How it picks the cause: the alarm that is furthest up, then the most severe, then the nearest. An alarm that began more than 15 minutes
after its supposed effect is not taken for the cause, an alarm of severity info never is, and a sensor that sends nothing says nothing
about what it measures. In a loop, the alarm that came first counts as the cause.

The starter pack **Ice arena** has the alarms of these pictures.

## What partners see

If you share a pump but not the ice pad, your partner learns that the pump feeds *something that is not shared with them*, not what it
is. An alarm counts such things without naming them.

## Try it without an arena

`smctl city-sim` sets up a small arena with its relationships and plays it. After three minutes the brine pump stops, a few minutes later the
ice gets too warm, and after 20 minutes the pump runs again:

```sh
smctl packs install ice-arena my-workspace
smctl city-sim my-workspace
```

It also sets up a town hall whose heating runs all weekend, for the page [Buildings](buildings.md), a brook that gets onto a road
in heavy rain, for the page [Floods](floods.md), a street and a lot
for the page [Parking](parking.md), and bins for the page [Waste bins](waste-bins.md).

Its ice warms far faster than real ice, so that you don't have to wait. Everything that the program adds is labelled `town=simulated`, so use a
workspace of its own.

## What it does not do yet

- It knows what hangs together, not how strongly. A pump that feeds two pads puts both at risk, whatever their size.
- The list of old alarms does not say what explained them then. [Replay](replay.md) shows how things hung together at any moment.
- It cannot try out "what if I switch this off" with numbers.
- It does not read models from other programs, such as Brick, Haystack or IFC files. The kinds are close to those of Brick, so that
  this can come.

The requests and rules are in the [reference](../README.md#relationships).
