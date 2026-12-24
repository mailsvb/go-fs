package supervisor

import (
	"log/slog"

	"github.com/mailsvb/go-fs/internal/service"
	"github.com/mailsvb/go-fs/internal/smb"
)

// The SMB server.
func init() {
	register(entry{
		name:    "smb",
		order:   orderSMB,
		enabled: func(e env) bool { return e.cfg.SMB.Enabled },
		create: func(e env, log *slog.Logger) (service.Server, error) {
			return smb.New(e.cfg.SMB, e.cfg.SMBUsers(), log)
		},
		reload: func(s service.Server, e env) error {
			return s.(*smb.Server).Reload(e.cfg.SMB, e.cfg.SMBUsers())
		},
	})
}
