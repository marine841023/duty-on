package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/skip2/go-qrcode"
	bolt "go.etcd.io/bbolt"
)

type topupOrder struct {
	ID, UID, Receipt string
	Cents, Credits   int
	Expires          time.Time
}

func storeJSON(bucket *bolt.Bucket, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return bucket.Put([]byte(key), data)
}

func (store *Store) reserveTopup(uid string, yuan int) (order topupOrder, err error) {
	if yuan != 20 && yuan != 50 {
		return order, errPayment
	}
	err = store.creditTransaction(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("topups"))
		index := "latest/" + uid + "/" + strconv.Itoa(yuan)
		if last := bucket.Get([]byte(index)); last != nil {
			if err := json.Unmarshal(bucket.Get(last), &order); err != nil {
				return err
			}
			if order.Receipt == "" && time.Now().Before(order.Expires) {
				return nil
			}
		}
		id, err := randHex(16)
		if err != nil {
			return err
		}
		order = topupOrder{ID: id, UID: uid, Cents: yuan * 100, Credits: yuan * 100 / creditCents, Expires: time.Now().UTC().Add(10 * time.Minute)}
		if err := storeJSON(bucket, id, order); err != nil {
			return err
		}
		return bucket.Put([]byte(index), []byte(id))
	})
	return
}

func (store *Store) findTopup(uid, id string) (order topupOrder, err error) {
	err = store.creditTransaction(func(tx *bolt.Tx) error {
		if len(id) != 32 {
			return errPayment
		}
		if err := json.Unmarshal(tx.Bucket([]byte("topups")).Get([]byte(id)), &order); err != nil || order.UID != uid {
			return errPayment
		}
		return nil
	})
	return
}

func (store *Store) settleTopup(id string, fields map[string]string) error {
	if len(id) != 32 || fields["trxstatus"] != "0000" || fields["trxid"] == "" {
		return errPayment
	}
	switch fields["trxcode"] {
	case "VSP501", "VSP511", "VSP541", "VSP551":
	default:
		return errPayment
	}
	return store.creditTransaction(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("topups"))
		var order topupOrder
		if err := json.Unmarshal(bucket.Get([]byte(id)), &order); err != nil {
			return errPayment
		}
		amount, err := strconv.Atoi(fields["trxamt"])
		if err != nil || amount != order.Cents {
			return errPayment
		}
		if original := fields["initamt"]; original != "" {
			amount, err := strconv.Atoi(original)
			if err != nil || amount != order.Cents {
				return errPayment
			}
		}
		receipt := fields["trxid"]
		if order.Receipt == receipt {
			return nil
		}
		receipts := tx.Bucket([]byte("paymentReceipts"))
		if order.Receipt != "" || receipts.Get([]byte(receipt)) != nil {
			return errPayment
		}
		wallet, err := loadCreditWallet(tx, order.UID)
		if err != nil {
			return err
		}
		wallet.Balance += order.Credits
		order.Receipt = receipt
		if err := storeJSON(tx.Bucket([]byte("wallets")), order.UID, wallet); err != nil {
			return err
		}
		if err := receipts.Put([]byte(receipt), []byte(id)); err != nil {
			return err
		}
		return storeJSON(bucket, id, order)
	})
}

func (app *App) paymentRoutes(mux *http.ServeMux) {
	gateway, _ := configuredAllinpay()
	app.registerPayments(mux, gateway)
}

func (app *App) registerPayments(mux *http.ServeMux, gateway *allinpay) {
	unavailable := func(w http.ResponseWriter) { generationError(w, 503, "充值暂未开放，请稍后再试") }
	mux.HandleFunc("/api/payments/create", app.requireAuth(method("POST", func(w http.ResponseWriter, r *http.Request) {
		if gateway == nil {
			unavailable(w)
			return
		}
		var input struct {
			Yuan int `json:"yuan"`
		}
		if readJSON(w, r, &input, 1024) != nil {
			return
		}
		order, err := app.store.reserveTopup(r.Context().Value(uidKey{}).(string), input.Yuan)
		if errors.Is(err, errPayment) {
			generationError(w, 400, "请选择 20 元或 50 元充值档位")
			return
		}
		if err != nil {
			unavailable(w)
			return
		}
		reply, err := gateway.request(r.Context(), "/unitorder/nativepay", map[string]string{"version": "12", "trxamt": strconv.Itoa(order.Cents), "reqsn": order.ID, "body": "DutyOn 积分充值", "expiretime": order.Expires.In(time.FixedZone("CST", 8*3600)).Format("20060102150405"), "notify_url": gateway.notify})
		if err != nil || reply["payinfo"] == "" {
			generationError(w, 502, "未取得支付码，请稍后重试")
			return
		}
		png, err := qrcode.Encode(reply["payinfo"], qrcode.Medium, 256)
		if err != nil {
			unavailable(w)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"id": order.ID, "qr": png, "credits": order.Credits, "expires": order.Expires})
	})))
	mux.HandleFunc("/api/payments/status", app.requireAuth(method("GET", func(w http.ResponseWriter, r *http.Request) {
		uid := r.Context().Value(uidKey{}).(string)
		order, err := app.store.findTopup(uid, r.URL.Query().Get("id"))
		if err != nil {
			generationError(w, 404, "订单不存在")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"paid": order.Receipt != "", "expired": time.Now().After(order.Expires)})
	})))
	mux.HandleFunc("/api/payments/confirm", app.requireAuth(method("POST", func(w http.ResponseWriter, r *http.Request) {
		if gateway == nil {
			unavailable(w)
			return
		}
		order, err := app.store.findTopup(r.Context().Value(uidKey{}).(string), r.URL.Query().Get("id"))
		if err != nil {
			generationError(w, 404, "订单不存在")
			return
		}
		paid := order.Receipt != ""
		if !paid {
			reply, err := gateway.request(r.Context(), "/tranx/queryconfirm", map[string]string{"version": "12", "reqsn": order.ID})
			if err != nil {
				generationError(w, 502, "暂时无法核实付款，请稍后再查，不要重复付款")
				return
			}
			if reply["trxstatus"] == "0000" {
				if err := app.store.settleTopup(order.ID, reply); err != nil {
					generationError(w, 409, "支付信息不一致，请联系管理员核对")
					return
				}
				paid = true
			}
		}
		writeJSON(w, 200, map[string]bool{"paid": paid})
	})))
	mux.HandleFunc("/api/payments/notify", method("POST", func(w http.ResponseWriter, r *http.Request) {
		if gateway == nil {
			unavailable(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "fail", 400)
			return
		}
		fields := map[string]string{}
		for key, values := range r.PostForm {
			if len(values) != 1 {
				http.Error(w, "fail", 400)
				return
			}
			fields[key] = values[0]
		}
		if !gateway.verified(fields) || fields["signtype"] != "RSA" {
			http.Error(w, "fail", 400)
			return
		}
		if fields["trxstatus"] == "0000" {
			if err := app.store.settleTopup(fields["cusorderid"], fields); err != nil {
				http.Error(w, "fail", 409)
				return
			}
		}
		w.Write([]byte("success"))
	}))
}
