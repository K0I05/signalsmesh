package mqtt

import (
	"context"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

// broker starts one with two devices, "a" and "b".
func broker(t *testing.T, name string) (addr string, db *store.Store, ids, tokens [2]string) {
	t.Helper()
	oldPoll, oldCheck := PollEvery, RecheckEvery
	PollEvery, RecheckEvery = 100*time.Millisecond, 200*time.Millisecond
	db, err := store.Open(t.Context(), testdb.URL(t, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.CreateWorkspace(t.Context(), model.Workspace{Name: "Site", Slug: "site"})
	for i, n := range []string{"a", "b"} {
		d, token, err := db.CreateDevice(t.Context(), model.Resource{OwnerWorkspace: ws.ID, Name: n})
		if err != nil {
			t.Fatal(err)
		}
		ids[i], tokens[i] = d.ID, token
	}
	addr = freePort(t)
	b, err := Start(addr, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(); PollEvery, RecheckEvery = oldPoll, oldCheck })
	time.Sleep(100 * time.Millisecond)
	return
}

func join(t *testing.T, addr, token, clientID string, clean bool) (c paho.Client, lost chan error) {
	t.Helper()
	lost = make(chan error, 1)
	c = paho.NewClient(paho.NewClientOptions().AddBroker("tcp://" + addr).SetUsername(token).SetClientID(clientID).
		SetCleanSession(clean).SetAutoReconnect(false).SetConnectionLostHandler(func(_ paho.Client, err error) { lost <- err }))
	if tok := c.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("connect: %v", tok.Error())
	}
	t.Cleanup(func() { c.Disconnect(10) })
	return c, lost
}

func stored(db *store.Store, id, stream string) bool {
	for range 30 {
		if l, err := db.Latest(context.Background(), id); err == nil && l[stream].Value != nil {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// A token that was replaced ends the connection that was made with it.
func TestReplacedTokenDisconnects(t *testing.T) {
	addr, db, ids, tokens := broker(t, "mqtt_token")
	_, lostA := join(t, addr, tokens[0], "a", true)
	b, lostB := join(t, addr, tokens[1], "b", true)
	if _, err := db.RotateDeviceToken(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lostA:
	case <-time.After(3 * time.Second):
		t.Fatal("still connected with the old token")
	}
	b.Publish(StreamsTopic, 1, false, `{"x": 1}`).WaitTimeout(3 * time.Second)
	if !stored(db, ids[1], "x") {
		t.Error("the other device was cut off too")
	}
	if err := db.DeleteResource(t.Context(), ids[1]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lostB:
	case <-time.After(3 * time.Second):
		t.Fatal("still connected after the device was deleted")
	}
}

// A device that comes back before the broker noticed that it was gone keeps
// sending, and a kept session keeps its subscriptions.
func TestComingBack(t *testing.T) {
	addr, db, ids, tokens := broker(t, "mqtt_back")
	first, _ := join(t, addr, tokens[0], "gateway", false)
	got := make(chan string, 4)
	first.Subscribe(CommandsPrefix+ids[0], 1, nil).WaitTimeout(3 * time.Second)
	again := paho.NewClient(paho.NewClientOptions().AddBroker("tcp://" + addr).SetUsername(tokens[0]).SetClientID("gateway").
		SetCleanSession(false).SetAutoReconnect(false).SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) { got <- m.Topic() }))
	if tok := again.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatal(tok.Error())
	}
	defer again.Disconnect(10)
	time.Sleep(300 * time.Millisecond) // the old connection has ended by now
	again.Publish(StreamsTopic, 1, false, `{"x": 1}`).WaitTimeout(3 * time.Second)
	if !stored(db, ids[0], "x") {
		t.Error("what it sent after coming back was not stored")
	}
	if _, err := db.CreateCommand(t.Context(), store.Command{ResourceID: ids[0], Name: "reboot"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Error("no commands after coming back")
	}
}

// Two devices that call themselves the same don't get in each other's way.
func TestSameClientID(t *testing.T) {
	addr, db, ids, tokens := broker(t, "mqtt_same")
	a, lost := join(t, addr, tokens[0], "esp32", false)
	join(t, addr, tokens[1], "esp32", false)
	select {
	case err := <-lost:
		t.Fatalf("the second device ended the first one's connection: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	a.Publish(StreamsTopic, 1, false, `{"x": 1}`).WaitTimeout(3 * time.Second)
	if !stored(db, ids[0], "x") || stored(db, ids[1], "x") {
		t.Error("not stored for the device that sent it")
	}
}
