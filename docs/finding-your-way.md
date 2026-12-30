# Finding your way

## The menu

![The Overview page with a map of two systems](images/overview.png)

| Part | Pages |
| --- | --- |
| **Monitor** | Overview, Systems, Dashboards, Devices, Assets, Relationships, Cameras, Road forecast, Weather alerts, Winter maintenance, Fields, Buildings, Signals, Vehicles, Alarms, Operator log, Calibrations, Incidents, Work zones, Approvals, Ask |
| **Process** | Flows, Calculations, Automations, Reports |
| **Connect** | Edge nodes, Device types, Integrations, LoRaWAN, Firmware |
| **Manage** | Workspaces, Sharing, Starter packs, Admin |

A red number next to Alarms or Incidents counts the open ones. Admin is there for install admins only.

## Help

These guides are part of the app and work without the internet.

- **?** next to the title of a page or a form opens the guide about it beside your work, at the right place. The key **?** does the same.
- **Help and guides** at the top of the menu has all guides, the reference, and a search over every word of them.
- **Ctrl K** finds guides too, by their headings.

![A guide beside the page that it is about](images/help-panel.png)

New here? [How do I …?](how-to.md) has short answers, and [The ideas behind it](ideas.md) says what the words mean.

## The workspace list

The list at the top left decides what you see. Devices, dashboards and alarms cover the workspace you pick **and everything
inside it**. Pages where you set things up, such as Integrations, show only that one workspace.

If a page looks empty, look there first: you may be in another workspace.

## Overview

The first page is a map with everything that has a position, and beside it what needs someone, the most urgent first. Click a
system, a device or a line in the list to open it. **Summary** shows counts, open alarms and dashboards instead, and
**Replay** takes you [back to any moment](replay.md).

[The map and systems](systems.md) says what the marks mean, and how to filter and save a view.

*Quiet* means that a device sent nothing for over an hour. For a device that reports less often, add the label `quiet_after`,
such as `quiet_after=26h`.

## Find anything

Press **Ctrl K** (or click **Find**) and type part of a name. Devices, systems, dashboards, workspaces, pages and guides come up; the arrow keys
and Enter open one.

![Searching for everything with km-4 in its name](images/find.png)

## Ask

**Ask** answers questions such as "which freezers were above -15 °C last night?" from the data you may see. It can read and
change nothing. It needs an [Anthropic API key](../README.md#assistant), and sends your question and the data it looks up to
Anthropic.

## Your account

Click your email address at the bottom of the menu.

![Your account with the theme, password and two-factor sign-in](images/account.png)

- **Appearance:** dark, light, or as your device is set. It is kept in this browser only.
- **Two-factor sign-in:** press **Set up**, scan the code with an authenticator app, and store the ten recovery codes away
  from your phone.
- **Where you are signed in:** end a session on a computer you no longer use.
- **API tokens:** for scripts and the [command line](../README.md#command-line). They end after a year unless you choose
  otherwise.

## On a phone

<img src="images/phone.png" width="300" alt="A dashboard on a phone, with the tiles below each other">

The menu folds into a bar at the top and the tiles of a dashboard go below each other. Choose **Add to Home Screen** in your
browser to have it open like an app.
