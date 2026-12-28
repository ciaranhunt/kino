package sqlite

import "context"

func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return errStoreClosed
	}
	return s.DB.PingContext(ctx)
}
