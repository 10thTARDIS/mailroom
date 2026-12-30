// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	"mailroom/internal/weekly"
)

// ---- Area.schedule and Area/deliverNow (ADR-083) -----------------------------

// areaScheduleArg is `schedule` in a create or update: minutes after local midnight, days
// 0 (Sunday) to 6 (Saturday) and an IANA zone, the form quietHours has.
type areaScheduleArg struct {
	At       *int    `json:"at"`
	Days     []int   `json:"days"`
	TimeZone *string `json:"timeZone"`
}

// parseAreaSchedule parses a `schedule` value; null is none.
func parseAreaSchedule(raw json.RawMessage) (*weekly.Time, *SetError) {
	if isJSONNull(raw) {
		return nil, nil
	}
	bad := func(why string) *SetError {
		return &SetError{Type: setInvalidProps, Description: "schedule: " + why, Properties: []string{"schedule"}}
	}
	var a areaScheduleArg
	if err := json.Unmarshal(raw, &a); err != nil || a.At == nil || a.TimeZone == nil {
		return nil, bad("must be null or an object with at, days and timeZone")
	}
	t := weekly.Time{Minute: *a.At, Zone: *a.TimeZone}
	for _, d := range a.Days {
		if d < 0 || d > 6 {
			return nil, bad("days are 0 (Sunday) to 6 (Saturday)")
		}
		t.Days |= 1 << uint(d)
	}
	if err := t.Validate(); err != nil {
		return nil, bad(err.Error())
	}
	return &t, nil
}

// areaScheduleObject renders the schedule, and nextDeliveryAt beside it. Both are null for
// an area without one.
func areaScheduleObject(v store.AreaView) (schedule, next any) {
	if v.Schedule == nil {
		return nil, nil
	}
	days := []int{}
	for d := 0; d < 7; d++ {
		if v.Schedule.Days&(1<<uint(d)) != 0 {
			days = append(days, d)
		}
	}
	if v.DeliveredThrough != nil {
		if at, err := v.Schedule.Next(*v.DeliveredThrough); err == nil {
			next = at.UTC().Format(time.RFC3339)
		}
	}
	return map[string]any{"at": v.Schedule.Minute, "days": days, "timeZone": v.Schedule.Zone}, next
}

type areaDeliverArgs struct {
	AccountID string `json:"accountId"`
	AreaID    string `json:"areaId"`
}

// areaDeliverNow is "Show now": the bundle's waiting mail comes in before its time. The
// schedule stays. Nothing is pushed: the person is looking at it.
func (a *API) areaDeliverNow(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args areaDeliverArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	areaID, err := ulid.Parse(args.AreaID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "areaId is not a valid id"}
	}
	var d store.BundleDelivery
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var found bool
		var err error
		d, found, err = tx.DeliverBundle(ctx, areaID, time.Now())
		switch {
		case errors.Is(err, store.ErrAreaNotFound):
			return &MethodError{Type: errInvalidArguments, Description: "no such area"}
		case err != nil:
			return &MethodError{Type: errServerFail, Description: err.Error()}
		case !found:
			return &MethodError{Type: errInvalidArguments, Description: "this area has no schedule"}
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{
		"accountId": userID.String(), "areaId": areaID.String(), "delivered": d.Messages,
	}), nil
}
