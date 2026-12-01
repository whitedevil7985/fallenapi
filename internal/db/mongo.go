/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package db

import (
	"ashokshau/tgmusic/internal/cache"
	"ashokshau/tgmusic/internal/config"
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Database encapsulates the MongoDB connection, database, collections, and caches.
type Database struct {
	client      *mongo.Client
	DB          *mongo.Database
	chatDB      *mongo.Collection
	userDB      *mongo.Collection
	playlistDB  *mongo.Collection
	assistantDB *mongo.Collection
	authDB      *mongo.Collection
	langDB      *mongo.Collection
	cacheDB     *mongo.Collection

	chatCache      *cache.Cache[*Chats]
	userCache      *cache.Cache[*Users]
	assistantCache *cache.Cache[int]
	authCache      *cache.Cache[[]int64]
	langCache      *cache.Cache[string]
	loggerCache    *cache.Cache[bool]
	blChatsCache   *cache.Cache[[]int64]
	blUsersCache   *cache.Cache[[]int64]
}

// Instance is the global singleton for the database.
var Instance *Database

// InitDatabase initializes the database connection and sets up the global instance.
func InitDatabase(botID int64) error {
	if botID <= 0 {
		return fmt.Errorf("invalid Telegram bot ID: %d", botID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	opts := options.Client().ApplyURI(config.MongoUri).
		SetMinPoolSize(10).
		SetMaxConnecting(10).
		SetMaxConnIdleTime(10 * time.Minute).
		SetConnectTimeout(20 * time.Second)

	client, err := mongo.Connect(opts)
	if err != nil {
		return err
	}

	db := client.Database(config.DbName)
	collection := func(name string) *mongo.Collection {
		return db.Collection(botCollectionName(name, botID))
	}

	Instance = &Database{
		client:      client,
		DB:          db,
		chatDB:      collection("chats"),
		userDB:      collection("users"),
		playlistDB:  collection("playlists"),
		assistantDB: collection("assistant"),
		authDB:      collection("auth"),
		langDB:      collection("lang"),
		cacheDB:     collection("cache"),

		chatCache:      cache.NewCache[*Chats](20 * time.Minute),
		userCache:      cache.NewCache[*Users](20 * time.Minute),
		assistantCache: cache.NewCache[int](20 * time.Minute),
		authCache:      cache.NewCache[[]int64](20 * time.Minute),
		langCache:      cache.NewCache[string](20 * time.Minute),
		loggerCache:    cache.NewCache[bool](20 * time.Minute),
		blChatsCache:   cache.NewCache[[]int64](20 * time.Minute),
		blUsersCache:   cache.NewCache[[]int64](20 * time.Minute),
	}

	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		Instance = nil
		return fmt.Errorf("failed to ping database: %w", err)
	}

	slog.Info("[DB] The MongoDB connection has been established.",
		"bot_id", botID,
		"database", config.DbName,
	)
	return nil
}

// botCollectionName keeps each Telegram bot's records in its own collection
// while allowing multiple bots to share one MongoDB database.
func botCollectionName(name string, botID int64) string {
	return fmt.Sprintf("%s_bot_%d", name, botID)
}

func toKey(id int64) string {
	return strconv.FormatInt(id, 10)
}

// Close gracefully closes the database connection.
func (db *Database) Close() error {
	ctx, cancel := db.ctx()
	defer cancel()

	slog.Info("[DB] Closing the database connection...")
	return db.client.Disconnect(ctx)
}

func (db *Database) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}
