package auth

import (
	"sync"
	"testing"
)

func TestSetConfigConcurrentRace(t *testing.T) {
	s := &Service{Registration: "open", BlockedFile: []string{"admin"}}
	s.Blocked = s.BlockedFile
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = s.RegistrationMode()
				b, w := s.BlockedLists()
				_, _ = ValidateGamertag("ValidRacer", b, w)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 200; j++ {
			mode := "open"
			if j%2 == 0 {
				mode = "invite"
			}
			s.SetConfig(mode, true, []string{"reserved"}, []string{"badword"})
		}
	}()
	wg.Wait()
}
