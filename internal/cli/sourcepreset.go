package cli

import (
	"context"
	"fmt"

	"yardr.dev/yardr/internal/store"
)

func presetGrantRefusal(ctx context.Context, st store.API, src, call, preset, connector string, err error) error {
	s, getErr := st.GetSource(ctx, src)
	if getErr == nil {
		d, declarationErr := s.Declaration()
		if declarationErr == nil {
			if call != "read" {
				if _, ok := d.Call(call); !ok {
					return fmt.Errorf("preset %s of connector %s grants %s, which the yard's declaration of source %s lacks: it is older than the connector's. Apply the connector again to bring it up to date: yardr connector apply %s", preset, connector, call, src, connector)
				}
			}
		}
	}
	return fmt.Errorf("preset %s of connector %s: %w", preset, connector, err)
}
