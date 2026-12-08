package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

var errPayment = errors.New("支付信息校验失败")

type allinpay struct {
	merchant, appID, notify, gateway string
	private                          *rsa.PrivateKey
	platform                         *rsa.PublicKey
	client                           *http.Client
}

func paymentKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(data); block != nil {
		return block.Bytes, nil
	}
	return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(data)), ""))
}

func configuredAllinpay() (*allinpay, error) {
	payment := &allinpay{merchant: os.Getenv("ALLINPAY_CUSID"), appID: os.Getenv("ALLINPAY_APPID"), notify: os.Getenv("ALLINPAY_NOTIFY_URL"), gateway: "https://vsp.allinpay.com/apiweb", client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if os.Getenv("ALLINPAY_SANDBOX") == "1" {
		payment.gateway = "https://syb-test.allinpay.com/apiweb"
	}
	notify, err := url.Parse(payment.notify)
	if err != nil || notify.Scheme != "https" || notify.Hostname() == "" || (notify.Port() != "" && notify.Port() != "443") || notify.Path != "/api/payments/notify" || notify.RawQuery != "" || notify.Fragment != "" || notify.User != nil || payment.appID == "" || payment.merchant == "" {
		return nil, errPayment
	}
	der, err := paymentKey(os.Getenv("ALLINPAY_PRIVATE_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		payment.private = key
	} else {
		key, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, err
		}
		payment.private, _ = key.(*rsa.PrivateKey)
	}
	der, err = paymentKey(os.Getenv("ALLINPAY_PLATFORM_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKIXPublicKey(der); err == nil {
		payment.platform, _ = key.(*rsa.PublicKey)
	} else {
		payment.platform, _ = x509.ParsePKCS1PublicKey(der)
	}
	if payment.private == nil || payment.platform == nil || payment.private.N.Cmp(payment.platform.N) == 0 {
		return nil, errPayment
	}
	return payment, nil
}

func paymentDigest(fields map[string]string) []byte {
	keys := make([]string, 0, len(fields))
	for key, value := range fields {
		if key != "sign" && value != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+fields[key])
	}
	sum := sha1.Sum([]byte(strings.Join(parts, "&")))
	return sum[:]
}

func (payment *allinpay) verified(fields map[string]string) bool {
	sig, err := base64.StdEncoding.DecodeString(fields["sign"])
	return err == nil && fields["cusid"] == payment.merchant && fields["appid"] == payment.appID && rsa.VerifyPKCS1v15(payment.platform, crypto.SHA1, paymentDigest(fields), sig) == nil
}

func (payment *allinpay) request(ctx context.Context, path string, fields map[string]string) (map[string]string, error) {
	nonce, err := randHex(16)
	if err != nil {
		return nil, err
	}
	fields["randomstr"] = nonce
	fields["cusid"] = payment.merchant
	fields["appid"] = payment.appID
	fields["signtype"] = "RSA"
	sig, err := rsa.SignPKCS1v15(rand.Reader, payment.private, crypto.SHA1, paymentDigest(fields))
	if err != nil {
		return nil, err
	}
	form := url.Values{"sign": {base64.StdEncoding.EncodeToString(sig)}}
	for key, value := range fields {
		form.Set(key, value)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", payment.gateway+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := payment.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var reply map[string]string
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&reply) != nil || reply["retcode"] != "SUCCESS" || reply["reqsn"] != fields["reqsn"] || !payment.verified(reply) {
		return nil, errPayment
	}
	return reply, nil
}
