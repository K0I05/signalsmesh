# Finding your way

## The menu

![The Overview page of a road](images/overview.png)

| Part | Pages |
| --- | --- |
| **Monitor** | Overview, Dashboards, Devices, Assets, Cameras, Signals, Alarms, Operator log, Incidents, Approvals, Ask |
| **Process** | Flows, Calculations, Automations, Reports |
| **Connect** | Device types, Integrations, LoRaWAN, Firmware |
| **Manage** | Workspaces, Sharing, Starter packs, Admin |

A red number next to Alarms or Incidents counts the open ones. Admin is there for install admins only.

## The workspace list

The list at the top left decides what you see. Devices, dashboards and alarms cover the workspace you pick **and everything
inside it**. Pages where you set things up, such as Integrations, show only that one workspace.

If a page looks empty, look there first: you may be in another workspace.

## Overview

The first page says what needs you: open incidents, proposals that wait for a yes, what runs automatically, devices that went
quiet, and open alarms. *Quiet* means that a device sent nothing for over an hour. For a device that reports less often,
add the label `quiet_after`, such as `quiet_after=26h`.

**A map at the top.** Press **Show a map here** and tick one of the maps on your dashboards. Everyone in the workspace sees it
from then on. Click a device or a road on it to open it. **Choose maps** changes the choice.

![Choosing a map for the Overview page](images/overview-choose.png)

The button is there for people who can edit, once a dashboard has a map tile. The highway corridor pack puts its map there by
itself.

## Find anything

Press **Ctrl K** (or click **Find**) and type part of a name. Devices, dashboards, workspaces and pages come up; the arrow keys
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
