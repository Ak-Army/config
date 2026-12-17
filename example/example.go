package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/Ak-Army/config"
	"github.com/Ak-Army/config/backend/env"
	"github.com/Ak-Army/config/backend/file"
	"github.com/Ak-Army/config/crypto"
	"github.com/Ak-Army/config/crypto/aesgcm"
)

type Config struct {
	// APIKey is stored as an ENC(...) value in config.json and decrypted on
	// load; produce such values with cmd/configcrypt.
	APIKey               string        `config:"api-key,encrypted"`
	RecallCheckInterval  time.Duration `config:"recall-check-interval"`
	QueueThreshold       int           `config:"queue-threshold"`
	CallCheckInterval    time.Duration `config:"call-check-interval"`
	CallConsumer         time.Duration `config:"call-consumer"`
	CallRemoveInterval   time.Duration `config:"call-remove-interval"`
	FailedCallThreshold  int64         `config:"failed-call-threshold"`
	StatPublishInterval  time.Duration `config:"stat-publish-interval"`
	AutoRemoveInterval   time.Duration `config:"auto-remove-interval"`
	DialerProjectCheck   time.Duration `config:"dialer-project-check"`
	StatCrawlingInterval time.Duration `config:"stat-crawling-interval"`
	Amd2Config           *Amd2Config   `config:"amd2"`
}

type Amd2Config struct {
	Active              bool     `config:"active"`
	PhoneNumberPrefixes []string `config:"phone-number-prefixes"`
	// AppParams keeps the app-params block undecoded: its shape depends on the
	// app driving amd2, so main loads it into the matching struct at runtime.
	AppParams *config.SubConfig `config:"app-params"`
}

type Amd2AppParams struct {
	Record         int    `config:"record"`
	AnalyzedLength int64  `config:"analyzed_length"`
	Filepath       string `config:"filepath"`
}

// Amd2AppParamsSecond is the second shape the same app-params block can take.
// It shares no field with Amd2AppParams and may hold encrypted values of its
// own — the sub-config is resolved with the loader's crypto and sources.
type Amd2AppParamsSecond struct {
	Mode      string  `config:"mode"`
	Threshold float64 `config:"threshold"`
	APIKey    string  `config:"api-key,encrypted"`
}

// Default returns a freshly initialised Config holding the default values.
func (*Config) Default() *Config {
	return &Config{
		RecallCheckInterval: 30,
		QueueThreshold:      400,
		CallCheckInterval:   10,
		CallConsumer:        10,
		FailedCallThreshold: 10,
		CallRemoveInterval:  1,
		StatPublishInterval: 1,
		AutoRemoveInterval:  30,
		DialerProjectCheck:  60,
		Amd2Config:          &Amd2Config{},
	}
}

// Set scales the raw numeric values into the durations the app expects.
func (*Config) Set(conf *Config) {
	conf.RecallCheckInterval *= time.Second
	conf.CallCheckInterval *= time.Second
	conf.CallConsumer *= time.Millisecond
	conf.CallRemoveInterval *= time.Second
	conf.StatPublishInterval *= time.Second
	conf.AutoRemoveInterval *= time.Second
	conf.DialerProjectCheck *= time.Second
	conf.StatCrawlingInterval *= time.Second
}

func main() {
	loader, err := config.NewLoader(context.Background(),
		env.New(env.WithDefaults("config/default")),
		file.New(file.WithPath("config/config.json")),
	)
	if err != nil {
		log.Fatal(err)
	}
	cr, err := crypto.New("config/config.keyring", func(key []byte) (crypto.Decrypter, error) {
		return aesgcm.New(key)
	})
	if err != nil {
		log.Fatal(err)
	}
	loader.SetCrypto(cr)
	c := config.NewStore[Config](&Config{})
	if err := config.Load(loader, c); err != nil {
		log.Fatal(err)
	}
	conf, err := c.Config()
	if err != nil {
		log.Fatal(err)
	}
	shown := conf
	shown.APIKey = mask(conf.APIKey)
	fmt.Printf("%+v\n", shown)

	// The same app-params block is loaded into whichever struct the app needs;
	// the values already held by the target act as its defaults.
	params := &Amd2AppParams{Record: 1}
	if err := conf.Amd2Config.AppParams.Load(params); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("app params: %+v\n", params)

	second := &Amd2AppParamsSecond{}
	if err := conf.Amd2Config.AppParams.Load(second); err != nil {
		log.Fatal(err)
	}
	shownSecond := *second
	shownSecond.APIKey = mask(second.APIKey)
	fmt.Printf("second app params: %+v\n", shownSecond)
}

// mask stands in for a decrypted secret when printing: its length shows that
// decryption worked without revealing the value.
func mask(secret string) string {
	return fmt.Sprintf("<%d chars>", len(secret))
}
