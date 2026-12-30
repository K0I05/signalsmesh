# Alarms by text and phone call

An email about a barn whose fans stopped is no use at three in the morning. A **call list** texts and calls people one after the other
until somebody says that they take care of it: the first person, and if they do not answer in time, the next one.

![An alarm on two phones: the first person missed the call, the second one is on the phone](images/calls-phones.png)

The farm, the people and the numbers in these pictures are made up, and the phones are simulated. SignalsMesh has been tried with the
simulated phone service only, **not with a real Twilio account yet**. Make a test with your own phones before you count on it.

## What you need

- **An account at [Twilio](https://www.twilio.com)** with a phone number that can text and call. It is your own account, and Twilio charges
  you for each text and call. A service that takes the same requests works too.
- **The key for secrets** on the server (`SIGNALSMESH_SECRET_KEY`, see [Running a server](administration.md)), which keeps the token of the
  account encrypted.
- **An internet connection that stays up.** The server sends the texts and calls over the internet. If the power or the line at the farm
  goes down together with the fans, a server at the farm cannot call anybody. Run it somewhere else, and let a
  [silent](alarms.md) alarm rule tell you when the barn stops sending.

This does not replace the alarm of a barn controller, a fire alarm or a service that people watch day and night.

## Set up the phone service

An admin of the workspace does this once. Workspaces inside it use the same account, unless they get their own.

1. Open **Alarms**, then the tab **Call lists**, and press **Set up**.
2. Enter the account SID and the auth token from Twilio's console. If you made an API key there, enter its SID too and its secret in place of
   the token. A key can be withdrawn without changing anything else.
3. Enter the number that texts and calls, with + and the country code, like `+19025550100`.
4. Tick **The phone service can reach this server** if the server has an https address on the internet (`SIGNALSMESH_PUBLIC_URL`). People
   can then answer a call by pressing 1. Without it, the call asks them to answer the text message instead. The server fetches those answers
   itself, so this also works for a server that nobody can reach.

Phone companies filter texts from numbers they do not know. Twilio recommends a short code or a verified toll-free number for texts in
Canada, and the rules for numbers change, so ask Twilio what your number needs before you rely on texts. With both a text and a call, one of
the two still gets through if the other is held back.

The starter pack for [livestock barns](barns.md) comes with rules that call a list named Barn.

## Make a call list

You need the role editor.

1. Press **New call list** and give it a name, such as Barn.
2. Add the people in the order in which they are told, and choose a text, a call or both for each. A call wakes people, a text says what it is
   about. Ask people before you add them.
3. Say how many minutes each has to answer, and how often to go through the list.
4. Save, press **Test and log**, and try each person. They get a text or call that says that it is a test, and you see whether their answer
   comes back.

![Three people on a call list, in the order in which they are told](images/calls-edit.png)

**At most in an hour** keeps a flood of alarms from running up a bill. At the limit the list waits and says so on the page.

## Use it in an alarm rule

Edit the rule under **Alarms**, **Rules**, and choose the list at **Text and call**. A rule names its list, so the lists of a workspace also
work for the rules of the workspaces inside it. If one of those has its own list with that name, its own counts.

## What happens when an alarm is raised

1. The first person gets the text, and the phone rings for 25 seconds.
2. If nobody answers within the minutes you set, the next person is told, and the text says for how long the alarm has been on. Somebody who
   can be reached in no way is passed over at once.
3. **Pressing 1 during the call, or answering the text with 1, OK, yes or oui,** says that you take care of it. The alarm is then
   acknowledged with your name, the others get a text that you have it, and nobody else is called. Picking up is not enough: it could be
   the voicemail.
4. When the alarm is over, those who got a text about it get another one.
5. When everybody had their turns and nobody answered, the alarm says so in the app. An answer that comes later still counts, for a day.

![The alarm in the app says who was told and who is next](images/calls-alarm.png)

**Texts and calls** under an alarm shows each one, when it went out and how it went.

![Each text and call of an alarm, with who answered](images/calls-log.png)

Good to know:

- **Several alarms at once** make one round of calls, not one each. Alarms that come up later are added with one more text, and an answer
  counts for all that the person was told.
- **Acknowledging or shelving the alarm in the app** stops the calls too, and those who were told get a text.
- **When the phone service cannot be reached,** the list waits and tries again every 15 seconds. Nobody loses their turn, and the alarm shows
  what is wrong.
- **After somebody took it, nobody is called again** about the same alarm, also when it stays on for hours. If that worries you, add a second
  rule for the same reading that waits longer, such as 30 minutes, with a list of its own.
- An editor sees the whole phone numbers. Viewers see the last four digits.

## Try it without an account

The simulated phones show on a web page what people would get, and you answer there.

```sh
smctl phone-sim
```

Open `http://127.0.0.1:8290`. In the app, set up the phone service with the account SID that the program printed, any token, any number and
the address `http://127.0.0.1:8290`, on a server that runs on the same computer. Tick that the service can reach the server if
`SIGNALSMESH_PUBLIC_URL` is `http://localhost:8080` or another address of that server. Then test a list, or have a rule raise an alarm.
`--absent +19025550101` makes a phone that never picks up.

## If it does not work

| What you see | Look at |
| --- | --- |
| No phone service is set up | an admin sets it up in this workspace or one above it |
| Authenticate (error 20003) | the account SID or the token is wrong, or the API key was withdrawn |
| A text stays at "sent" or is "not delivered" | the phone company held it back; ask Twilio what your number needs |
| Pressing 1 says that an error occurred | the phone service cannot reach `SIGNALSMESH_PUBLIC_URL`; untick the box and answer by text |
| An answer by text does nothing | it has to begin with 1, OK, yes or oui, and come from the number on the list |
| The rule calls nobody | the name of the list in the rule, and whether the alarm was acknowledged or shelved |
