# Alarms

![Open alarms](images/alarms.png)

The **Alarms** page has what is **Open**, what is **Shelved**, the **History** and the **Rules**. Alarms that nobody has
acknowledged come first, then the worst.

## Make a rule

Press **New rule**, or build it with a preview: open **Flows**, press **New…** and choose **Alarm rule**.

![The alarm builder, with the last day and where the alarm would have been raised](images/alarm-builder.png)

1. **Devices:** which ones, by label.
2. **Reading:** the stream to watch.
3. **Raise when:** the limit, and how long it has to last. The chart shows when it would have been raised over the last 24
   hours, 7 or 30 days. Drag the line to try another limit.
4. **Tell:** the email addresses and the webhook to call. Emails need a mail server; see
   [Running a server](administration.md#email). To text and call people one after the other until somebody answers, choose a
   [call list](alarm-calls.md).

The time in **For** saves a lot of false alarms: a freezer door that opens for a minute is not a fault. Look at the preview before
you save, and raise the time or the limit until it shows only what you would have wanted to hear about.

A rule can also wait for a reading that stops coming (**silent**). After the server starts, or its computer wakes from standby, such
rules wait two minutes before they raise anything, so that equipment can connect again and send what it kept. Equipment that is
still quiet then raises its alarm.

An alarm clears by itself when the reading is back on the good side. Where [quality checks](data-quality.md) look at the readings, a
label says when an alarm rests on a reading that is suspect, or when its sensor is bad and nobody knows whether it is over.

## Work with an alarm

| Button | Does |
| --- | --- |
| **Acknowledge** | says that somebody is on it; the alarm stays open until it clears |
| **Note…** | the same, with a few words |
| **Shelve…** | silences this rule on this device for a while, for up to a week |
| **Open incident** | starts an [incident](highway-corridor.md#work-on-an-incident) with what the alarm knows |

**Shelving** is for a fault that you know about or a sensor that is being replaced. While it lasts, nothing is counted, emailed or
sent. When the time is up and the fault is still there, people are told after all. Always give a reason: the next shift reads it.

Click on the time of an alarm to see [what everything was like at that moment](replay.md).

![Shelving an alarm](images/shelve.png)

If you say how your equipment hangs together, an alarm names what it affects, and those that it explains stand below it. See
[Relationships](relationships.md).

## The operator log

**Operator log** keeps what happened in order: alarms, commands with who sent them and why, tags, and what people write.

![The operator log with a note for the shift](images/operator-log.png)

- **Write a note** adds a line.
- **Hand over** puts a note at the top for the next shift. It stays until the next one, for a week at most.
- **Download** saves what the filters show.

Nobody can change or remove a line afterwards.
