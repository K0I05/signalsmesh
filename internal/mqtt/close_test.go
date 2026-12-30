package mqtt

import (
	"sync"
	"testing"
	"time"
)

// The broker stops also while clients come and go.
func TestCloseWhileClientsLeave(t *testing.T) {
	for range 300 {
		b, err := Start("127.0.0.1:0", nil)
		if err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						b.srv.Clients.Delete("gone")
					}
				}
			})
		}
		done := make(chan struct{})
		go func() { _ = b.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the broker does not stop")
		}
		close(stop)
		wg.Wait()
	}
}
