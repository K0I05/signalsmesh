package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func connect(addr, user string) (paho.Client, error) {
	opts := paho.NewClientOptions().AddBroker("tcp://" + addr).SetUsername(user).
		SetClientID(fmt.Sprintf("test-%d", time.Now().UnixNano())).SetConnectTimeout(3 * time.Second).SetAutoReconnect(false)
	c := paho.NewClient(opts)
	tok := c.Connect()
	tok.WaitTimeout(5 * time.Second)
	return c, tok.Error()
}

func TestPublishStoresSamples(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "mqtt"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.CreateWorkspace(ctx, model.Workspace{Name: "Site", Slug: "site"})
	dev, token, err := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "meter"})
	if err != nil {
		t.Fatal(err)
	}

	addr := freePort(t)
	b, err := Start(addr, db)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	time.Sleep(100 * time.Millisecond)

	if _, err := connect(addr, "smd_wrong"); err == nil {
		t.Fatal("bad token must be refused")
	}
	c, err := connect(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(100)
	tok := c.Publish(StreamsTopic, 1, false, `{"kwh": 42.5, "state": "on"}`)
	tok.WaitTimeout(5 * time.Second)
	if tok.Error() != nil {
		t.Fatal(tok.Error())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		latest, err := db.Latest(ctx, dev.ID)
		if err != nil {
			t.Fatal(err)
		}
		if latest["kwh"].Value == 42.5 && latest["state"].Value == "on" {
			if c, err := db.DeviceConnection(ctx, dev.ID, time.Time{}); err != nil {
				t.Fatal(err)
			} else if c.Via == store.ViaMQTT {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("published sample was not stored, or not noted as MQTT")
}

func TestCommandsOverMQTT(t *testing.T) {
	PollEvery = 100 * time.Millisecond
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "mqtt_cmd"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.CreateWorkspace(ctx, model.Workspace{Name: "Site", Slug: "site"})
	dev, token, _ := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "valve"})
	other, _, _ := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "pump"})

	addr := freePort(t)
	b, err := Start(addr, db)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	time.Sleep(100 * time.Millisecond)
	c, err := connect(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(100)

	// A device cannot listen to another device's commands.
	if tok := c.Subscribe(CommandsPrefix+other.ID, 1, nil); tok.WaitTimeout(3*time.Second) && tok.Error() == nil {
		if st, ok := tok.(*paho.SubscribeToken); ok && st.Result()[CommandsPrefix+other.ID] < 0x80 {
			t.Fatal("subscribed to another device's commands")
		}
	}
	got := make(chan []byte, 4)
	tok := c.Subscribe(CommandsPrefix+dev.ID, 1, func(_ paho.Client, m paho.Message) { got <- m.Payload() })
	tok.WaitTimeout(3 * time.Second)
	if tok.Error() != nil {
		t.Fatal(tok.Error())
	}
	cmd, err := db.CreateCommand(ctx, store.Command{ResourceID: dev.ID, Name: "open", Params: []byte(`{"pct": 50}`)}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		var m struct{ ID, Name string }
		_ = json.Unmarshal(p, &m)
		if m.ID != cmd.ID || m.Name != "open" {
			t.Fatalf("got %s", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command not delivered")
	}
	pt := c.Publish(CommandResultTopic, 1, false, fmt.Sprintf(`{"id": %q, "ok": true, "result": {"pct": 50}}`, cmd.ID))
	pt.WaitTimeout(3 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c2, _ := db.GetCommand(ctx, cmd.ID); c2.Status == "succeeded" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("result not stored")
}

func TestAttributesOverMQTT(t *testing.T) {
	PollEvery = 100 * time.Millisecond
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "mqtt_attr"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.CreateWorkspace(ctx, model.Workspace{Name: "Site", Slug: "site"})
	dev, token, _ := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "thermostat"})
	other, _, _ := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "pump"})
	if err := db.SetAttributes(ctx, dev.ID, store.ScopeShared, map[string]json.RawMessage{"setpoint": []byte(`21`)}); err != nil {
		t.Fatal(err)
	}

	addr := freePort(t)
	b, err := Start(addr, db)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	time.Sleep(100 * time.Millisecond)
	c, err := connect(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(100)

	if tok := c.Subscribe(AttributesPrefix+other.ID, 1, nil); tok.WaitTimeout(3*time.Second) && tok.Error() == nil {
		if st, ok := tok.(*paho.SubscribeToken); ok && st.Result()[AttributesPrefix+other.ID] < 0x80 {
			t.Fatal("subscribed to another device's attributes")
		}
	}
	got := make(chan map[string]any, 4)
	tok := c.Subscribe(AttributesPrefix+dev.ID, 1, func(_ paho.Client, m paho.Message) {
		var v map[string]any
		_ = json.Unmarshal(m.Payload(), &v)
		got <- v
	})
	tok.WaitTimeout(3 * time.Second)
	next := func() map[string]any {
		t.Helper()
		select {
		case v := <-got:
			return v
		case <-time.After(5 * time.Second):
			t.Fatal("attributes not pushed")
		}
		return nil
	}
	if v := next(); v["setpoint"] != 21.0 {
		t.Fatalf("first push %v", v)
	}
	// A change on any server reaches the device.
	if err := db.SetAttributes(ctx, dev.ID, store.ScopeShared, map[string]json.RawMessage{"mode": []byte(`"eco"`)}); err != nil {
		t.Fatal(err)
	}
	if v := next(); v["mode"] != "eco" || v["setpoint"] != 21.0 {
		t.Fatalf("after change %v", v)
	}
	if err := db.DeleteAttribute(ctx, dev.ID, store.ScopeShared, "setpoint"); err != nil {
		t.Fatal(err)
	}
	if v := next(); len(v) != 1 || v["mode"] != "eco" {
		t.Fatalf("after delete %v", v)
	}
	select {
	case v := <-got:
		t.Fatalf("pushed again without a change: %v", v)
	case <-time.After(400 * time.Millisecond):
	}

	// Client attributes reported by the device are stored.
	c.Publish(AttributesTopic, 1, false, `{"firmware": "1.4.2", "battery": {"pct": 88}}`).WaitTimeout(3 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m, _ := db.AttributeMap(ctx, dev.ID, store.ScopeClient)
		if string(m["firmware"]) == `"1.4.2"` && string(m["battery"]) == `{"pct": 88}` {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("client attributes not stored")
}

func TestPicturesOverMQTT(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "mqtt_images"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.CreateWorkspace(ctx, model.Workspace{Name: "Site", Slug: "site"})
	dev, token, err := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "cam"})
	if err != nil {
		t.Fatal(err)
	}
	addr := freePort(t)
	b, err := Start(addr, db)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	time.Sleep(100 * time.Millisecond)
	c, err := connect(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(100)
	var pic bytes.Buffer
	jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 320, 240)), nil)
	c.Publish(ImagesTopic, 1, false, []byte("not a picture")).WaitTimeout(time.Second)
	c.Publish(ImagesTopic, 1, false, pic.Bytes()).WaitTimeout(5 * time.Second)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got, err := db.Images(ctx, store.ImageFilter{DeviceID: dev.ID, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 1 && got[0].Width == 320 {
			return
		}
	}
	t.Fatal("the picture was not stored")
}
