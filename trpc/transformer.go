package trpc

import "encoding/json"

// Transformer converts values on their way to and from the client. It must
// match the transformer the @trpc/client links were built with. Use JSON for
// a client without one and SuperJSON for `transformer: superjson`.
type Transformer interface {
	// Serialize encodes a value the server sends: a procedure's output, an
	// error shape, or a whole line of a streamed batch.
	Serialize(v any) (json.RawMessage, error)

	// Deserialize unwraps one procedure input into plain JSON, which the
	// router then decodes into the procedure's input type. An empty result
	// means the client sent no input.
	Deserialize(raw json.RawMessage) (json.RawMessage, error)
}

// JSON is the identity transformer, for clients built without one.
var JSON Transformer = jsonTransformer{}

type jsonTransformer struct{}

func (jsonTransformer) Serialize(v any) (json.RawMessage, error) { return json.Marshal(v) }

func (jsonTransformer) Deserialize(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }
