package otlp

import (
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"google.golang.org/protobuf/encoding/protowire"
)

var errResponse = errors.New("invalid OTLP protobuf response")

// checkResponse parses the shared partial_success envelope in both Export responses.
func checkResponse(data []byte) error {
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeField(data)
		if n < 0 {
			return errResponse
		}
		if num == 1 {
			if typ != protowire.BytesType {
				return errResponse
			}
			_, _, tag := protowire.ConsumeTag(data)
			payload, _ := protowire.ConsumeBytes(data[tag:n])
			if err := partialSuccess(payload); err != nil {
				return err
			}
		}
		data = data[n:]
	}
	return nil
}

// partialSuccess reports rejected records and warnings without exposing server-provided text.
func partialSuccess(data []byte) error {
	var rejected uint64
	var warning bool
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeField(data)
		if n < 0 {
			return errResponse
		}
		_, _, tag := protowire.ConsumeTag(data)
		payload := data[tag:n]
		switch num {
		case 1:
			if typ != protowire.VarintType {
				return errResponse
			}
			rejected, _ = protowire.ConsumeVarint(payload)
		case 2:
			if typ != protowire.BytesType {
				return errResponse
			}
			msg, _ := protowire.ConsumeBytes(payload)
			warning = len(msg) > 0
		}
		data = data[n:]
	}
	if rejected > 0 || warning {
		otel.Handle(fmt.Errorf("OTLP collector reported partial success (%d rejected)", rejected))
	}
	return nil
}
