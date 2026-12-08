package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

const creditCents = 10

var errInsufficientCredits = errors.New("积分不足，请先充值或减少候选数量")

type creditWallet struct {
	Balance int `json:"balance"`
	Granted int `json:"granted"`
}

type creditEntry struct {
	Cost     int       `json:"cost"`
	Refunded bool      `json:"refunded"`
	Created  time.Time `json:"created"`
}

func (s *Store) creditTransaction(action func(*bolt.Tx) error) error {
	s.creditsMu.Lock()
	defer s.creditsMu.Unlock()
	dir := filepath.Join(s.dir, "settings")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	db, err := bolt.Open(filepath.Join(dir, "generation.db"), 0600, &bolt.Options{Timeout: 3 * time.Second})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"wallets", "ledger", "projects", "topups", "paymentReceipts"} {
			if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
				return err
			}
		}
		return action(tx)
	})
}

func loadCreditWallet(tx *bolt.Tx, uid string) (creditWallet, error) {
	var wallet creditWallet
	if data := tx.Bucket([]byte("wallets")).Get([]byte(uid)); data != nil {
		if err := json.Unmarshal(data, &wallet); err != nil {
			return creditWallet{}, err
		}
	}
	return wallet, nil
}

func (s *Store) creditBalance(uid string) (int, error) {
	var wallet creditWallet
	err := s.creditTransaction(func(tx *bolt.Tx) error {
		var err error
		wallet, err = loadCreditWallet(tx, uid)
		if err != nil {
			return err
		}
		data, err := json.Marshal(wallet)
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("wallets")).Put([]byte(uid), data)
	})
	return wallet.Balance, err
}

func generationCreditCost(cost, count int) int {
	if cost <= 0 || count <= 0 {
		return 0
	}
	return ((cost/count + creditCents - 1) / creditCents) * count
}

func (s *Store) readGenerationProject(uid, character string) ([]byte, error) {
	var data []byte
	err := s.creditTransaction(func(tx *bolt.Tx) error {
		data = append(data, tx.Bucket([]byte("projects")).Get([]byte(uid+"/"+character))...)
		return nil
	})
	return data, err
}

func (s *Store) saveGenerationProject(uid string, project *generationProject, data []byte) error {
	return s.creditTransaction(func(tx *bolt.Tx) error {
		wallet, err := loadCreditWallet(tx, uid)
		if err != nil {
			return err
		}
		ledger := tx.Bucket([]byte("ledger"))
		for _, job := range project.Jobs {
			if job.CreditCost <= 0 {
				continue
			}
			key := []byte(uid + "/" + project.Character + "/" + job.ID)
			entry := creditEntry{Cost: job.CreditCost, Created: time.Now().UTC()}
			if previous := ledger.Get(key); previous != nil {
				if err := json.Unmarshal(previous, &entry); err != nil {
					return err
				}
			} else {
				wallet.Balance -= entry.Cost
			}
			if job.Billing == "released" && !entry.Refunded {
				wallet.Balance += entry.Cost
				entry.Refunded = true
			}
			encoded, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			if err = ledger.Put(key, encoded); err != nil {
				return err
			}
		}
		if wallet.Balance < 0 {
			return errInsufficientCredits
		}
		encoded, err := json.Marshal(wallet)
		if err != nil {
			return err
		}
		if err = tx.Bucket([]byte("wallets")).Put([]byte(uid), encoded); err != nil {
			return err
		}
		return tx.Bucket([]byte("projects")).Put([]byte(uid+"/"+project.Character), data)
	})
}
