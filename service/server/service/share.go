package service

import (
	"fmt"
	"github.com/v2rayA/v2rayA/db/configure"
)

func GetSharingAddress(w *configure.Which) (string, error) {
	return GetSharingAddressAtRevision(w, "")
}

func GetSharingAddressAtRevision(w *configure.Which, revision string) (addr string, err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := checkNodesRevision(revision); err != nil {
		return "", err
	}
	if w == nil {
		return "", fmt.Errorf("which can not be nil")
	}
	if w.TYPE == configure.SubscriptionType {
		subscriptions := configure.GetSubscriptions()
		ind := w.ID - 1
		if ind < 0 || ind >= len(subscriptions) {
			return "", fmt.Errorf("id exceed range")
		}
		addr = subscriptions[ind].Address
	} else {
		var tsr *configure.ServerRaw
		tsr, err = w.LocateServerRaw()
		if err != nil {
			return
		}
		addr = tsr.ServerObj.ExportToURL()
		if addr == "" {
			return "", fmt.Errorf("an error occurred while generating the address")
		}
	}
	return
}
