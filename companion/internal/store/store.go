package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("pairing not found")

type Pairing struct {
	PairToken      string
	RecipientID    string
	SojuWsURL      string
	Username       string
	Password       string
	Nick           string
	PinnedChannels []string
	LastNotifiedAt time.Time
	NotifiedMsgIDs []string
}

type Store struct {
	db  *sql.DB
	gcm cipher.AEAD
}

func Open(dbPath string, encKey []byte) (*Store, error) {
	if len(encKey) != 32 {
		return nil, fmt.Errorf("encryption key must be 32 bytes, got %d", len(encKey))
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;`); err != nil {
		db.Close()
		return nil, err
	}
	const schema = `
	CREATE TABLE IF NOT EXISTS pairings (
		pair_token TEXT PRIMARY KEY,
		recipient_id TEXT,
		soju_ws_url TEXT NOT NULL,
		username TEXT NOT NULL,
		password_enc BLOB NOT NULL,
		nick TEXT NOT NULL,
		pinned_channels_json TEXT NOT NULL,
		last_notified_at TEXT NOT NULL,
		notified_msg_ids_json TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_pairings_recipient ON pairings(recipient_id);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, gcm: gcm}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) encrypt(plain string) ([]byte, error) {
	nonce := make([]byte, s.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return s.gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (s *Store) decrypt(ciphertext []byte) (string, error) {
	ns := s.gcm.NonceSize()
	if len(ciphertext) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := s.gcm.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Store) UpsertPairing(p Pairing) error {
	_, err := s.UpsertPairingClean(p)
	return err
}

// UpsertPairingClean stores or updates p and removes any prior rows sharing a non-empty recipient_id, returning their removed pair tokens.
func (s *Store) UpsertPairingClean(p Pairing) ([]string, error) {
	encPass, err := s.encrypt(p.Password)
	if err != nil {
		return nil, err
	}
	pinned := p.PinnedChannels
	if pinned == nil {
		pinned = []string{}
	}
	pinnedJSON, err := json.Marshal(pinned)
	if err != nil {
		return nil, err
	}
	ids := p.NotifiedMsgIDs
	if ids == nil {
		ids = []string{}
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	lastAt := p.LastNotifiedAt.UTC()
	if lastAt.IsZero() {
		lastAt = time.Now().UTC()
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var removedTokens []string
	if p.RecipientID != "" {
		rows, err := tx.Query(`SELECT pair_token FROM pairings WHERE recipient_id = ? AND pair_token != ?`, p.RecipientID, p.PairToken)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tok string
			if err := rows.Scan(&tok); err != nil {
				rows.Close()
				return nil, err
			}
			removedTokens = append(removedTokens, tok)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		if len(removedTokens) > 0 {
			if _, err := tx.Exec(`DELETE FROM pairings WHERE recipient_id = ? AND pair_token != ?`, p.RecipientID, p.PairToken); err != nil {
				return nil, err
			}
		}
	}

	_, err = tx.Exec(`
		INSERT INTO pairings (
			pair_token, recipient_id, soju_ws_url, username, password_enc,
			nick, pinned_channels_json, last_notified_at, notified_msg_ids_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(pair_token) DO UPDATE SET
			recipient_id = excluded.recipient_id,
			soju_ws_url = excluded.soju_ws_url,
			username = excluded.username,
			password_enc = excluded.password_enc,
			nick = excluded.nick,
			pinned_channels_json = excluded.pinned_channels_json,
			last_notified_at = excluded.last_notified_at,
			notified_msg_ids_json = excluded.notified_msg_ids_json
	`, p.PairToken, p.RecipientID, p.SojuWsURL, p.Username, encPass,
		p.Nick, string(pinnedJSON), lastAt.Format(time.RFC3339Nano), string(idsJSON))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return removedTokens, nil
}

func (s *Store) scanPairing(row *sql.Row) (*Pairing, error) {
	var p Pairing
	var encPass []byte
	var pinnedJSON, lastAtStr, idsJSON string
	err := row.Scan(
		&p.PairToken, &p.RecipientID, &p.SojuWsURL, &p.Username, &encPass,
		&p.Nick, &pinnedJSON, &lastAtStr, &idsJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Password, err = s.decrypt(encPass)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(pinnedJSON), &p.PinnedChannels)
	_ = json.Unmarshal([]byte(idsJSON), &p.NotifiedMsgIDs)
	p.LastNotifiedAt, _ = time.Parse(time.RFC3339Nano, lastAtStr)
	return &p, nil
}

func (s *Store) GetByToken(token string) (*Pairing, error) {
	row := s.db.QueryRow(`SELECT pair_token, recipient_id, soju_ws_url, username, password_enc, nick, pinned_channels_json, last_notified_at, notified_msg_ids_json FROM pairings WHERE pair_token = ?`, token)
	return s.scanPairing(row)
}

func (s *Store) GetByRecipientID(recipientID string) (*Pairing, error) {
	row := s.db.QueryRow(`SELECT pair_token, recipient_id, soju_ws_url, username, password_enc, nick, pinned_channels_json, last_notified_at, notified_msg_ids_json FROM pairings WHERE recipient_id = ? LIMIT 1`, recipientID)
	return s.scanPairing(row)
}

func (s *Store) UpdateNotifyCursor(pairToken string, lastAt time.Time, msgIDs []string) error {
	if len(msgIDs) > 200 {
		msgIDs = msgIDs[len(msgIDs)-200:]
	}
	idsJSON, err := json.Marshal(msgIDs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE pairings SET last_notified_at = ?, notified_msg_ids_json = ? WHERE pair_token = ?`,
		lastAt.UTC().Format(time.RFC3339Nano), string(idsJSON), pairToken)
	return err
}
