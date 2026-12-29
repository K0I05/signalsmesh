# Incidents and work zones across agencies

A crash on a highway is rarely one agency's business, and neither is a closed lane. This guide shows how a road agency lets the
police follow an incident, plans road work, and exchanges work zones with others who do not use SignalsMesh.

![Work zones of two agencies and an incident on the Overview map](images/work-zones-map.png)

On the map, orange is work that goes on, red is a road that is closed, and sand is work planned for the next seven days. **Work zones**
at the bottom switches them off and on.

## Share an incident

The other agency needs a workspace on the same server.

1. **Pick your partners once.** An admin opens **Sharing** and presses **Add a partner** under *Partners for incidents*. That shares nothing
   yet. It lets editors share incidents with them when it matters.
2. **Share it.** On the incident's page, press **Share** in *Shared with*. Choose the partner, whether they may write notes, whether they
   see what was sent to signs, signals and cameras, and an end if you know one.

   ![Sharing an incident with the police](images/incident-share-form.png)

3. **Tell them what they need.** A note stays inside your agency unless you tick that the partners may read it.

   ![The owner's page: with whom it is shared, and which notes they see](images/incident-share.png)

4. **Stop** ends the share at once. What they wrote stays in your log.

The partner finds it in their own list of incidents and on their map, and sees it change as you work. They do not see your tasks, calls,
plans, labels or the names of your staff, and they cannot change anything.

![The same incident as the police see it](images/incident-partner.png)

## Plan road work

![The list of work zones](images/work-zones.png)

1. Open **Work zones** and press **New work zone**.
2. Name the road, the direction and the times.
3. Click along the road on the map, in the direction of travel. Drag a corner to move it.
4. Say what happens to the lanes, from the left edge of the road. Start from one of the usual layouts if one fits.
5. Add the signs, arrow boards and cameras that belong to it. This is a record only: it sends them nothing.

![The form of a work zone](images/work-zone-form.png)

While it goes on, the crew or the control room says so on its page: **Work began now**, **Workers are there**, **Work ended now**. Once
someone said that work began, it goes on until someone says it ended. After its planned end it is shown as *running late*.

![A work zone with what happens there now](images/work-zone.png)

To show work zones to another workspace, share them under **Sharing** by their labels, such as `corridor=900`. They see them live, without
your devices.

## Exchange work zones with everyone else

Many road agencies publish their work zones in one format, the Work Zone Data Exchange (WZDx). Navigation services can read it too.

![The feeds that are read, and the one that is published](images/work-zone-feeds.png)

**To read a feed**, open **Work zones**, then **Feeds**, and press **Add a feed**. Paste its address. If the feed covers a whole state, press
**Around our devices** to keep only what is near. The US Department of Transportation keeps a
[list of feeds](https://data.transportation.gov/d/69qe-yiui).

**To publish yours**, press **Publish a feed**, name your agency, and give the address to those who should read it. Only work zones with
*Put it in the feed for others* ticked are in it. **New address** stops the old one if it went too far.

This was tried with the public feed of the Kentucky Transportation Cabinet and between two SignalsMesh workspaces. The published feed
has not been checked by a navigation service or by the US DOT's own validator.
