package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

type grant struct {
	User, UID, Reference   string
	Credits, Before, After int
	At                     time.Time
}

func main() {
	dir := flag.String("data", "/data", "existing data volume")
	user := flag.String("user", "", "exact account name")
	ref := flag.String("ref", "", "unique grant reference")
	amount := flag.Int("credits", 0, "test credits")
	flag.Parse()
	if *user == "" || *ref == "" || *amount <= 0 || *amount > 1000000 {
		log.Fatal("invalid grant")
	}
	data, err := os.ReadFile(filepath.Join(*dir, "users.json"))
	if err != nil {
		log.Fatal(err)
	}
	var accounts struct{ Users []struct{ ID, Name string } }
	if err = json.Unmarshal(data, &accounts); err != nil {
		log.Fatal(err)
	}
	uid := ""
	for _, account := range accounts.Users {
		if account.Name == *user {
			if uid != "" {
				log.Fatal("ambiguous user")
			}
			uid = account.ID
		}
	}
	if uid == "" {
		log.Fatal("unknown user")
	}
	path := filepath.Join(*dir, "settings", "generation.db")
	if _, err = os.Stat(path); err != nil {
		log.Fatal(err)
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	record := grant{User: *user, UID: uid, Reference: *ref, Credits: *amount, At: time.Now().UTC()}
	err = db.Update(func(tx *bolt.Tx) error {
		grants, err := tx.CreateBucketIfNotExists([]byte("testGrants"))
		if err != nil {
			return err
		}
		if prev := grants.Get([]byte(*ref)); prev != nil {
			if json.Unmarshal(prev, &record) != nil || record.UID != uid || record.Credits != *amount {
				return errors.New("grant reference conflict")
			}
			return nil
		}
		wallets := tx.Bucket([]byte("wallets"))
		if wallets == nil {
			return errors.New("wallets missing")
		}
		var wallet map[string]json.RawMessage
		if err := json.Unmarshal(wallets.Get([]byte(uid)), &wallet); err != nil {
			return err
		}
		if err := json.Unmarshal(wallet["balance"], &record.Before); err != nil {
			return err
		}
		record.After = record.Before + *amount
		if record.After < record.Before {
			return errors.New("balance overflow")
		}
		wallet["balance"], _ = json.Marshal(record.After)
		updated, err := json.Marshal(wallet)
		if err != nil {
			return err
		}
		if err = wallets.Put([]byte(uid), updated); err != nil {
			return err
		}
		audit, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return grants.Put([]byte(*ref), audit)
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d + %d = %d; ref %s\n", record.User, record.Before, record.Credits, record.After, record.Reference)
}
