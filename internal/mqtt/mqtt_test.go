package mqtt

import (
	"context"
	"fmt"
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
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("published sample was not stored")
}
