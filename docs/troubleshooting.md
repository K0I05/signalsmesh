# When something does not work

Find what you see, and go through the list from the top. For the server itself, see
[Running a server](administration.md#when-something-is-wrong).

## A page is empty, or a device is missing

1. Look at the workspace list at the top left. A page shows the workspace you picked, and pages where things are set up show only that
   one, not those inside it.
2. Clear the search and the filters on the page.
3. Press **Ctrl K** and type part of the name. It finds devices in every workspace that you may see.
4. Still nothing? You may not have access. Somebody with the role admin sees who has under **Members**. If it came through a share, the
   share may have ended.

## A device sends nothing

A device with no data, or one that stopped sending: open the device and its tab **Connection**. It says which way the data
should come, when it last did, and which messages were not taken, with the reason.

| It says or you see | Do this |
| --- | --- |
| nothing ever arrived | compare the server, port and token in the device with those on the tab. Over MQTT the token is the username |
| the token is refused | make a new one on the tab, and put it in the device |
| it worked until now | look whether the device has power and network. Did somebody make a new token or move the device? |
| messages are refused | read the reason. Often the message is not JSON, or the clock of the device is wrong: times more than a day ahead are refused |
| refused with 429 | the workspace has used up its points for today. An install admin can raise the [quota](administration.md#users-limits-and-looks) |
| some streams are missing | the device type may be strict, and refuse streams that it does not list |

To find out whether it is the device or the server, send a reading from your computer with the token of the device:

```sh
curl -X POST http://localhost:8080/api/v1/ingest -H "Authorization: Device smd_..." -d '{"test": 1}'
```

If `test` shows up under **Readings**, the server is fine and the fault is in the device or its network.

## Equipment behind an edge node

Open **Edge nodes** and the node.

- **Not connected:** is `smedge` running on its computer, and can that computer reach the server? Does its file have the `token` and `app`?
- **Connected, but one device fails:** its line says why. **Test connection** in its settings reads everything once.
- **The values are wrong:** compare the address, the number type and the scale with the manual of the equipment. Registers that are off by
  one are common.
- **It reads, but does not write:** that needs *Can be written* in the app and `allowWrites: true` in the file. See
  [The edge node](devices.md#set-it-up-in-the-app).

## A LoRaWAN device does not join

See [LoRaWAN](lorawan.md#when-it-does-not-join).

## A command is not carried out

Open the tab **Commands** of the device. It lists each one with its state.

| State | Means |
| --- | --- |
| queued | the device has not collected it. Is it connected? Battery devices look only now and then |
| sent | the device has it and did not answer yet |
| failed | the device or the edge node said no; the reason is there |
| expired | it was not done in time, so that it doesn't come as a surprise later |

If it is not sent at all, look for a tag **do not operate** at the top of the page of the device, and for a command that waits under
**Approvals**.

## An alarm did not come, or comes too often

- **It did not come:** open the rule and look at the preview. Do the labels fit the device? Is the time in **For** over? Is the alarm shelved?
- **It came, but no email:** check the addresses in the rule. If nobody gets any email, the server has no
  [mail server](administration.md#email).
- **It came, but nobody was called:** see [Alarms by text and phone call](alarm-calls.md#if-it-does-not-work).
- **It comes and goes:** give the rule a longer time in **For**.
- **It does not clear:** if it says **sensor is bad**, SignalsMesh does not know whether it is over. See
  [Data quality](data-quality.md#what-the-marks-do).

## A number looks wrong

1. Look for the marks **suspect** and **bad** beside it. A click on one says why.
2. Look when it came. An old number may only be old.
3. Is it worked out? Open **Flows**, click the stream and follow its lines back to the device.
4. The last hour or day of a flow may still change, because late readings count too.

## An automatic message does not go up on a sign

1. Does it wait for a yes under **Approvals**?
2. Did somebody keep automatic messages off this sign? The tab **Sign** says so.
3. Is the warning set to **Only watching**?
4. Does the sign show something more important? See [Decide what goes up](highway-corridor.md#decide-what-goes-up).

## The map has no background

The browser gets the background from a map server on the internet. Without the internet, the devices are still in their places. Whoever
runs the server can set up [a map server of your own](../README.md#configuration).

## I cannot sign in

- After ten wrong passwords or codes, wait 15 minutes.
- **Lost your phone?** Use one of the recovery codes that you stored when you set up two-factor sign-in.
- **Forgot your password?** It cannot be reset by email. An install admin can set a new one on the page **Admin**.

## Ask for help

Say what you did, what you saw and what you expected, with the time and the name of the device. The version is at the bottom of the menu.
Never send a token or a password. If your organization gave a support address, it is there too. Faults in SignalsMesh go to
[GitHub](https://github.com/K0I05/signalsmesh/issues), and security problems as [SECURITY.md](../SECURITY.md) says.
