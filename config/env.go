package config

import (
	"errors"
	"io/fs"
	"log"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

type Config struct {
	PostgresConfig
	RedisConfig
	StorageConfig
	DuitkuConfig
}

func InitEnv() {
	// File .env hanya untuk lokal. Di container konfigurasi datang dari environment,
	// jadi file yang tidak ada bukan error; nilai environment juga tidak ditimpa file.
	err := godotenv.Load(".env")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Fatalf("Failed to load .env file: %s", err.Error())
	}

	viper.AutomaticEnv()
}
