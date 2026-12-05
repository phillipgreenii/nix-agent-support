package keychain

import "context"

// Event is one keychain exec, reported so a spike of security launches can be
// attributed to a connector, a keychain service and an operation. It never
// carries the password, its digest, the account, or the tool's output.
type Event struct {
	// Connector names the backend that made the read (for example "jira").
	Connector string
	// Service is the keychain service name that was read.
	Service string
	// Op names why the read happened; see WithOp. Defaults to OpRead.
	Op string
	// Result is "ok" or the Kind of the failure.
	Result string
}

// OpRead is the Op of a read whose caller did not name one with WithOp.
const OpRead = "read"

// Recorder receives one Event per keychain exec.
type Recorder interface{ Record(Event) }

type opKey struct{}

// WithOp returns a context that labels the keychain reads made with it.
func WithOp(ctx context.Context, op string) context.Context {
	return context.WithValue(ctx, opKey{}, op)
}

func opFrom(ctx context.Context) string {
	if op, ok := ctx.Value(opKey{}).(string); ok && op != "" {
		return op
	}
	return OpRead
}

// Observed decorates a Keychain so every Password call (one security exec)
// emits exactly one Event to Rec.
type Observed struct {
	Inner     Keychain
	Connector string
	Rec       Recorder
}

var _ Keychain = Observed{}

// Password reads through Inner, then records the outcome.
func (o Observed) Password(ctx context.Context, service, account string) (string, error) {
	pw, err := o.Inner.Password(ctx, service, account)
	if o.Rec != nil {
		res := "ok"
		if err != nil {
			res = string(KindOf(err))
		}
		o.Rec.Record(Event{Connector: o.Connector, Service: service, Op: opFrom(ctx), Result: res})
	}
	return pw, err
}
