# Workspaces and sharing

## Workspaces

![Workspaces inside each other](images/workspaces.png)

A workspace owns its devices, dashboards and rules. Put one inside another when somebody should see both: people of the outer
one see everything in the inner ones, but not the other way around. A common layout is one for the organization and one inside it
for each site.

## People and what they may do

Press **Members** next to a workspace, then add or invite somebody and choose a role.

![The members of a workspace and their roles](images/members.png)

| Role | May |
| --- | --- |
| Viewer | look at everything |
| Editor | also send commands, and change devices, dashboards and rules |
| Admin | also manage members, sharing, integrations, secrets and public links |
| Owner | also decide about the workspace itself |

Give people the lowest role that does. A role also counts in all workspaces inside.

## Share with another organization

Sharing gives another workspace a look at some of your devices without a copy. They stay yours, and you can end it at any time.

![Sharing the weather stations of a road with another company](images/share-dialog.png)

1. Open **Sharing** in the workspace that owns the devices and press **Share**.
2. Choose what to share. With labels, such as `kind=road-weather`, devices you add later are included.
3. Choose who gets it.
4. Tick what they may do: see them, read their data, change attributes, send commands. Leave the last two off unless they
   really operate your equipment.
5. Narrow it down if you like: only some streams, only data from a certain day on, an end date, and whether they may pass it on.

![What is shared with others and what others share with you](images/sharing.png)

To show others only how a system is doing, share it under **Systems** by its labels. They see it on their map with its state, but not
its equipment.

Work zones are shared the same way, by their labels. An incident is shared from its own page while it goes on: see
[Incidents and work zones across agencies](across-agencies.md).

The other side finds the devices among their own and can use them on dashboards and in flows. When you end the share, that stops
at once.

For people without an account, a [public link](dashboards.md#show-it-to-others) to a dashboard is simpler.
