package audio

import (
	"io"
	"sync"
)

// capture is one running C capture pipeline. Close is idempotent because both
// the subscriber count reaching zero and the read loop ending can race.
type capture struct {
	reader  io.Reader
	label   string
	closeFn func()
	once    sync.Once
}

func (c *capture) Close() {
	if c == nil {
		return
	}
	c.once.Do(func() {
		if c.closeFn != nil {
			c.closeFn()
		}
		if closer, ok := c.reader.(io.Closer); ok {
			_ = closer.Close()
		}
	})
}
