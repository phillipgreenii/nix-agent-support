package settle

// The slow-wait and yield tests run over the fake world in runlock_fake_test.go.

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
