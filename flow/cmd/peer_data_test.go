package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/PeerDB-io/peerdb/flow/generated/protos"
	"github.com/PeerDB-io/peerdb/flow/pkg/common"
	"github.com/PeerDB-io/peerdb/flow/shared/exceptions"
)

func TestNewPeerConnectorApiError(t *testing.T) {
	t.Parallel()

	dialTimeout := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ETIMEDOUT}
	peerCreate := func(err error) error {
		return fmt.Errorf("failed to get postgres connector: %w", exceptions.NewPeerCreateError(err))
	}

	for _, tc := range []struct {
		err                    error
		name                   string
		sourceConnectionFailed bool
	}{
		{
			name:                   "dial timeout",
			err:                    peerCreate(fmt.Errorf("failed to create connection: %w", dialTimeout)),
			sourceConnectionFailed: true,
		},
		{
			name: "connection refused",
			err: peerCreate(fmt.Errorf("failed to create connection: %w",
				&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})),
			sourceConnectionFailed: true,
		},
		{
			name: "dns",
			err: peerCreate(fmt.Errorf("failed to create connection: %w",
				&net.DNSError{Err: "no such host", Name: "db.example.com", IsNotFound: true})),
			sourceConnectionFailed: true,
		},
		{
			name: "ssh tunnel setup",
			err: peerCreate(fmt.Errorf("failed to create ssh tunnel: %w",
				exceptions.NewSSHTunnelSetupError(errors.New("ssh: handshake failed")))),
			sourceConnectionFailed: true,
		},
		{
			name: "bad password",
			err: peerCreate(fmt.Errorf("failed to create connection: %w",
				exceptions.NewAuthError(&pgconn.PgError{Code: pgerrcode.InvalidPassword, Message: "password authentication failed"}))),
			sourceConnectionFailed: true,
		},
		{
			name:                   "connect deadline",
			err:                    peerCreate(fmt.Errorf("failed to create connection: %w", context.DeadlineExceeded)),
			sourceConnectionFailed: true,
		},
		{
			name: "internal failure while building connector",
			err:  peerCreate(errors.New("failed to fetch CDC Store setting: unexpected value")),
		},
		{
			name: "unsupported peer type",
			err:  peerCreate(errors.ErrUnsupported),
		},
		{
			name: "catalog unreachable while loading peer",
			err:  fmt.Errorf("failed to get postgres connector: %w", dialTimeout),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			apiErr := newPeerConnectorApiError(t.Context(), tc.err)
			require.Equal(t, codes.FailedPrecondition, apiErr.Code())
			require.Contains(t, apiErr.Error(), tc.err.Error())

			details := apiErr.GRPCStatus().Details()
			if !tc.sourceConnectionFailed {
				require.Empty(t, details)
				return
			}
			require.Len(t, details, 1)
			info, ok := details[0].(*errdetails.ErrorInfo)
			require.True(t, ok)
			require.Equal(t, common.ErrorInfoDomain, info.Domain)
			require.Equal(t, common.ErrorInfoReasonSourceConnectionFailed, info.Reason)
		})
	}
}

func TestRestoreRedactedSecrets(t *testing.T) {
	t.Parallel()

	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		stored := &protos.Peer{Name: "pg", Type: protos.DBType_POSTGRES, Config: &protos.Peer_PostgresConfig{
			PostgresConfig: &protos.PostgresConfig{
				Host:      "db",
				Database:  "old-db",
				Password:  "stored-pw",
				RootCa:    proto.String("stored-ca"),
				SshConfig: &protos.SSHConfig{Host: "bastion", PrivateKey: "stored-ssh-key"},
				ClientTls: &protos.ClientTlsConfig{Certificate: "stored-cert", PrivateKey: "stored-key"},
			},
		}}
		peer := &protos.Peer{Name: "pg", Type: protos.DBType_POSTGRES, Config: &protos.Peer_PostgresConfig{
			PostgresConfig: &protos.PostgresConfig{
				Host:      "db",
				Database:  "new-db",
				Password:  "********",
				RootCa:    proto.String("********"),
				SshConfig: &protos.SSHConfig{Host: "bastion", PrivateKey: "********"},
				ClientTls: &protos.ClientTlsConfig{Certificate: "new-cert", PrivateKey: ""},
			},
		}}

		require.NoError(t, restoreRedactedSecrets(peer, stored))
		cfg := peer.GetPostgresConfig()
		require.Equal(t, "new-db", cfg.Database)
		require.Equal(t, "stored-pw", cfg.Password)
		require.Equal(t, "stored-ca", cfg.GetRootCa())
		require.Equal(t, "stored-ssh-key", cfg.SshConfig.PrivateKey)
		require.Equal(t, "new-cert", cfg.ClientTls.Certificate)
		require.Empty(t, cfg.ClientTls.PrivateKey)
	})

	t.Run("clickhouse", func(t *testing.T) {
		t.Parallel()
		stored := &protos.Peer{Name: "ch", Type: protos.DBType_CLICKHOUSE, Config: &protos.Peer_ClickhouseConfig{
			ClickhouseConfig: &protos.ClickhouseConfig{
				Password:        "stored-pw",
				SecretAccessKey: "stored-secret",
				Certificate:     proto.String("stored-cert"),
			},
		}}
		peer := &protos.Peer{Name: "ch", Type: protos.DBType_CLICKHOUSE, Config: &protos.Peer_ClickhouseConfig{
			ClickhouseConfig: &protos.ClickhouseConfig{
				Password:        "",
				SecretAccessKey: "********",
				Certificate:     proto.String("********"),
				RootCa:          proto.String("********"),
			},
		}}

		require.NoError(t, restoreRedactedSecrets(peer, stored))
		cfg := peer.GetClickhouseConfig()
		require.Empty(t, cfg.Password)
		require.Equal(t, "stored-secret", cfg.SecretAccessKey)
		require.Equal(t, "stored-cert", cfg.GetCertificate())
		require.Nil(t, cfg.RootCa)
	})

	for name, mutate := range map[string]func(*protos.PostgresConfig){
		"host changed":     func(c *protos.PostgresConfig) { c.Host = "attacker" },
		"port changed":     func(c *protos.PostgresConfig) { c.Port = 6543 },
		"ssh host changed": func(c *protos.PostgresConfig) { c.SshConfig.Host = "attacker" },
		"ssh removed":      func(c *protos.PostgresConfig) { c.SshConfig = nil },
		"tls skipped":      func(c *protos.PostgresConfig) { c.SkipCertVerification = true },
		"root ca replaced": func(c *protos.PostgresConfig) { c.RootCa = proto.String("attacker-ca") },
		"root ca removed":  func(c *protos.PostgresConfig) { c.RootCa = nil },
		"host key removed": func(c *protos.PostgresConfig) { c.SshConfig.HostKey = "" },
		"tls host masked":  func(c *protos.PostgresConfig) { c.TlsHost = "********" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			newCfg := func() *protos.PostgresConfig {
				return &protos.PostgresConfig{
					Host: "db", Port: 5432, Password: "stored-pw", RootCa: proto.String("ca"),
					SshConfig: &protos.SSHConfig{Host: "bastion", Port: 22, HostKey: "hk"},
				}
			}
			stored := &protos.Peer{
				Name: "pg", Type: protos.DBType_POSTGRES,
				Config: &protos.Peer_PostgresConfig{PostgresConfig: newCfg()},
			}
			cfg := newCfg()
			cfg.Password = "********"
			mutate(cfg)
			peer := &protos.Peer{
				Name: "pg", Type: protos.DBType_POSTGRES,
				Config: &protos.Peer_PostgresConfig{PostgresConfig: cfg},
			}
			require.ErrorContains(t, restoreRedactedSecrets(peer, stored), "secrets must be entered again")
			require.Equal(t, "********", peer.GetPostgresConfig().Password)
		})
	}

	t.Run("clickhouse s3 endpoint changed", func(t *testing.T) {
		t.Parallel()
		stored := &protos.Peer{Name: "ch", Type: protos.DBType_CLICKHOUSE, Config: &protos.Peer_ClickhouseConfig{
			ClickhouseConfig: &protos.ClickhouseConfig{
				Host: "ch", Port: 9000,
				S3: &protos.S3Config{Url: "s3://b", Endpoint: proto.String("https://minio"), SecretAccessKey: proto.String("s")},
			},
		}}
		peer := &protos.Peer{Name: "ch", Type: protos.DBType_CLICKHOUSE, Config: &protos.Peer_ClickhouseConfig{
			ClickhouseConfig: &protos.ClickhouseConfig{
				Host: "ch", Port: 9000,
				S3: &protos.S3Config{Url: "s3://b", Endpoint: proto.String("https://attacker"), SecretAccessKey: proto.String("********")},
			},
		}}
		require.ErrorContains(t, restoreRedactedSecrets(peer, stored), "secrets must be entered again")
		require.Equal(t, "********", peer.GetClickhouseConfig().S3.GetSecretAccessKey())
	})

	t.Run("other peer types", func(t *testing.T) {
		t.Parallel()
		cfg := &protos.Peer_MongoConfig{MongoConfig: &protos.MongoConfig{Uri: "mongodb://db", Password: "stored-pw"}}
		stored := &protos.Peer{Name: "mo", Type: protos.DBType_MONGO, Config: cfg}
		peer := &protos.Peer{Name: "mo", Type: protos.DBType_MONGO, Config: &protos.Peer_MongoConfig{
			MongoConfig: &protos.MongoConfig{Uri: "mongodb://attacker", Password: "********"},
		}}
		require.ErrorContains(t, restoreRedactedSecrets(peer, stored), "only be kept for postgres and clickhouse")
		require.Equal(t, "********", peer.GetMongoConfig().Password)
	})

	t.Run("type mismatch", func(t *testing.T) {
		t.Parallel()
		stored := &protos.Peer{Name: "x", Type: protos.DBType_CLICKHOUSE, Config: &protos.Peer_ClickhouseConfig{
			ClickhouseConfig: &protos.ClickhouseConfig{Password: "stored-pw"},
		}}
		peer := &protos.Peer{Name: "x", Type: protos.DBType_POSTGRES, Config: &protos.Peer_PostgresConfig{
			PostgresConfig: &protos.PostgresConfig{Password: "********"},
		}}
		require.ErrorContains(t, restoreRedactedSecrets(peer, stored), "masked secrets can only be kept for the same peer type")
		require.Equal(t, "********", peer.GetPostgresConfig().Password)
	})
}
