package mtaarrivals

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
)

// The GTFS-Realtime fields the page reads, by message. Field numbers are
// from gtfs-realtime.proto. NYCT's extensions (field 1001) are skipped.
const (
	feedMessageHeader = 1
	feedMessageEntity = 2

	feedHeaderTimestamp = 3

	feedEntityTripUpdate = 3

	tripUpdateTrip           = 1
	tripUpdateStopTimeUpdate = 2

	tripDescriptorTripID               = 1
	tripDescriptorScheduleRelationship = 4
	tripDescriptorRouteID              = 5

	stopTimeUpdateArrival              = 2
	stopTimeUpdateDeparture            = 3
	stopTimeUpdateStopID               = 4
	stopTimeUpdateScheduleRelationship = 5

	stopTimeEventTime = 2

	tripCanceled = 3 // TripDescriptor.ScheduleRelationship CANCELED
	stopSkipped  = 1 // StopTimeUpdate.ScheduleRelationship SKIPPED
)

// Feed is the part of a GTFS-Realtime feed the page uses.
type Feed struct {
	// Timestamp is when the MTA generated the feed, in Unix seconds.
	Timestamp int64
	Trips     []Trip
}

// Trip is one trip update. Canceled trips are left out.
type Trip struct {
	ID      string
	RouteID string
	// Stops are the trip's remaining stops, in order. Skipped stops are
	// left out.
	Stops []StopTime
}

// StopTime is a predicted stop.
type StopTime struct {
	// StopID is a platform: a station ID with an N or S suffix.
	StopID string
	// Time is the predicted arrival, or departure if there is no arrival
	// (a trip's first stop), in Unix seconds; 0 if neither is given.
	Time int64
}

// ParseFeed decodes a GTFS-Realtime FeedMessage.
func ParseFeed(b []byte) (*Feed, error) {
	f := &Feed{}
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch {
		case num == feedMessageHeader && typ == protowire.BytesType:
			return fields(v, func(num protowire.Number, typ protowire.Type, _ []byte, n uint64) error {
				if num == feedHeaderTimestamp && typ == protowire.VarintType {
					f.Timestamp = int64(n) //nolint:gosec // a Unix time; overflow is just a bad time
				}
				return nil
			})
		case num == feedMessageEntity && typ == protowire.BytesType:
			return fields(v, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
				if num != feedEntityTripUpdate || typ != protowire.BytesType {
					return nil
				}
				t, ok, err := parseTripUpdate(v)
				if ok {
					f.Trips = append(f.Trips, t)
				}
				return err
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs-realtime: %w", err)
	}
	return f, nil
}

// parseTripUpdate decodes a TripUpdate; ok is false for a canceled trip.
func parseTripUpdate(b []byte) (t Trip, ok bool, err error) {
	canceled := false
	err = fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch num {
		case tripUpdateTrip:
			return fields(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch {
				case num == tripDescriptorTripID && typ == protowire.BytesType:
					t.ID = string(v)
				case num == tripDescriptorRouteID && typ == protowire.BytesType:
					t.RouteID = string(v)
				case num == tripDescriptorScheduleRelationship && typ == protowire.VarintType:
					canceled = n == tripCanceled
				}
				return nil
			})
		case tripUpdateStopTimeUpdate:
			st, skipped, err := parseStopTimeUpdate(v)
			if err == nil && !skipped {
				t.Stops = append(t.Stops, st)
			}
			return err
		}
		return nil
	})
	return t, err == nil && !canceled, err
}

func parseStopTimeUpdate(b []byte) (st StopTime, skipped bool, err error) {
	var arrival, departure int64
	err = fields(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch {
		case num == stopTimeUpdateStopID && typ == protowire.BytesType:
			st.StopID = string(v)
		case num == stopTimeUpdateScheduleRelationship && typ == protowire.VarintType:
			skipped = n == stopSkipped
		case (num == stopTimeUpdateArrival || num == stopTimeUpdateDeparture) && typ == protowire.BytesType:
			dst := &arrival
			if num == stopTimeUpdateDeparture {
				dst = &departure
			}
			return fields(v, func(num protowire.Number, typ protowire.Type, _ []byte, n uint64) error {
				if num == stopTimeEventTime && typ == protowire.VarintType {
					*dst = int64(n) //nolint:gosec // int64 field, sent as a varint
				}
				return nil
			})
		}
		return nil
	})
	st.Time = arrival
	if st.Time == 0 {
		st.Time = departure
	}
	return st, skipped, err
}

var errTruncated = errors.New("truncated or malformed message")

// fields calls fn for each field of the protobuf message b: v holds a
// length-delimited field's bytes, n a varint field's value. Other wire
// types are skipped.
func fields(b []byte, fn func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error) error {
	for len(b) > 0 {
		num, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return errTruncated
		}
		b = b[l:]
		var v []byte
		var n uint64
		switch typ {
		case protowire.VarintType:
			n, l = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			v, l = protowire.ConsumeBytes(b)
		default:
			l = protowire.ConsumeFieldValue(num, typ, b)
		}
		if l < 0 {
			return errTruncated
		}
		b = b[l:]
		if err := fn(num, typ, v, n); err != nil {
			return err
		}
	}
	return nil
}
