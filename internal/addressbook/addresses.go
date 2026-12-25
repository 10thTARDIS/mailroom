// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"fmt"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// MissingAddresses are the email addresses of a contact that one of its cards
// doesn't have.
type MissingAddresses struct {
	Card, Book ulid.ULID
	Addresses  []string
}

func missing(master []byte, userID ulid.ULID, c store.WritableCard) (out []string, err error) {
	card, err := openCard(master, userID, c.StoredCard)
	if err != nil {
		return nil, err
	}
	for _, a := range c.Of.Addresses {
		if n := store.NormalizeAddress(a.Address); !slices.Contains(card.Addresses, n) && !slices.Contains(c.Coming, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// MissingAddresses lists the cards of a contact that lack an address of its, and
// can be given it.
func (c *Connector) MissingAddresses(ctx context.Context, st *store.Store, userID, contact ulid.ULID) (out []MissingAddresses, err error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		cs, err := tx.GetContacts(ctx, []ulid.ULID{contact})
		if err != nil || len(cs) == 0 {
			return err
		}
		for _, k := range cs[0].Cards {
			if k.ID == (ulid.ULID{}) {
				continue
			}
			card, found, err := tx.ReadWritableCard(ctx, k.ID, false)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			without, err := missing(master, userID, card)
			if err != nil {
				return err
			}
			if len(without) > 0 {
				out = append(out, MissingAddresses{Card: k.ID, Book: k.Book, Addresses: without})
			}
		}
		return nil
	})
	return out, err
}

// AddAddresses sends addresses of a contact to its card, which must lack them.
func (c *Connector) AddAddresses(ctx context.Context, st *store.Store, userID, id ulid.ULID, addresses []string) error {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	return st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		card, found, err := tx.ReadWritableCard(ctx, id, true)
		if err != nil {
			return err
		}
		if !found {
			return store.ErrCantAddAddress
		}
		without, err := missing(master, userID, card)
		if err != nil {
			return err
		}
		var send []string
		for _, a := range addresses {
			n := store.NormalizeAddress(a)
			if !slices.Contains(without, n) {
				return store.ErrCantAddAddress
			}
			if !slices.Contains(send, n) {
				send = append(send, n)
			}
		}
		return tx.QueueCardAddresses(ctx, card, send)
	})
}
