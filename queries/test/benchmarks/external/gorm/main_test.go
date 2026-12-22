package gorm_bench_test

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	COUNT            = 500
	BOOKS_PER_AUTHOR = 1
	TOTAL_BOOKS      = COUNT * BOOKS_PER_AUTHOR

	M2M_SOURCES_COUNT      = 100
	M2M_TARGETS_COUNT      = 100
	M2M_TARGETS_PER_SOURCE = 10
	TOTAL_M2M_THROUGHS     = M2M_SOURCES_COUNT * M2M_TARGETS_PER_SOURCE
)

type Author struct {
	ID    uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name  string  `gorm:"column:name"`
	Books []*Book `gorm:"foreignKey:AuthorID;references:ID"`
}

func (Author) TableName() string { return "author_bench" }

type Book struct {
	ID       uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	Title    string  `gorm:"column:title"`
	AuthorID uint64  `gorm:"column:author_id"`
	Author   *Author `gorm:"foreignKey:AuthorID;references:ID"`
}

func (Book) TableName() string { return "book_bench" }

type M2MSource struct {
	ID      uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Title   string       `gorm:"column:title"`
	Targets []*M2MTarget `gorm:"many2many:m2m_through_bench;foreignKey:ID;joinForeignKey:source_id;References:ID;joinReferences:target_id"`
}

func (M2MSource) TableName() string { return "m2m_source_bench" }

type M2MTarget struct {
	ID      uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Name    string       `gorm:"column:name"`
	Sources []*M2MSource `gorm:"many2many:m2m_through_bench;foreignKey:ID;joinForeignKey:target_id;References:ID;joinReferences:source_id"`
}

func (M2MTarget) TableName() string { return "m2m_target_bench" }

type O2OTarget struct {
	ID   uint64   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string   `gorm:"column:name"`
	Main *O2OMain `gorm:"foreignKey:TargetID;references:ID"`
}

func (O2OTarget) TableName() string { return "o2o_nt_target_bench" }

type O2OMain struct {
	ID       uint64     `gorm:"column:id;primaryKey;autoIncrement"`
	Title    string     `gorm:"column:title"`
	TargetID uint64     `gorm:"column:target_id"`
	Target   *O2OTarget `gorm:"foreignKey:TargetID;references:ID"`
}

func (O2OMain) TableName() string { return "o2o_nt_main_bench" }

var (
	benchDB  *gorm.DB
	benchSQL *sql.DB
)

func TestMain(m *testing.M) {
	var err error
	benchSQL, err = sql.Open("sqlite3", "file::memory:?cache=shared&_loc=auto&mode=memory")
	if err != nil {
		log.Fatalf("open sqlite3: %v", err)
	}
	defer benchSQL.Close()

	ddl := []string{
		`CREATE TABLE author_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name TEXT);`,
		`CREATE TABLE book_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, title TEXT, author_id INTEGER REFERENCES author_bench(id));`,
		`CREATE TABLE m2m_source_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, title TEXT);`,
		`CREATE TABLE m2m_target_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name TEXT);`,
		`CREATE TABLE m2m_through_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, source_id INTEGER NOT NULL, target_id INTEGER NOT NULL);`,
		`CREATE TABLE o2o_nt_target_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name TEXT);`,
		`CREATE TABLE o2o_nt_main_bench (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, title TEXT, target_id INTEGER NOT NULL REFERENCES o2o_nt_target_bench(id));`,
	}
	for _, q := range ddl {
		if _, err := benchSQL.Exec(q); err != nil {
			log.Fatalf("exec ddl: %v", err)
		}
	}

	tx, err := benchSQL.Begin()
	if err != nil {
		log.Fatalf("begin: %v", err)
	}
	for i := range COUNT {
		if _, err := tx.Exec(`INSERT INTO author_bench (name) VALUES (?)`, fmt.Sprintf("BenchmarkAuthor #%d", i)); err != nil {
			log.Fatalf("insert author: %v", err)
		}
	}
	for i := range TOTAL_BOOKS {
		if _, err := tx.Exec(`INSERT INTO book_bench (title, author_id) VALUES (?, ?)`, fmt.Sprintf("BenchmarkBook #%d", i), (i%COUNT)+1); err != nil {
			log.Fatalf("insert book: %v", err)
		}
	}
	for i := range M2M_SOURCES_COUNT {
		if _, err := tx.Exec(`INSERT INTO m2m_source_bench (title) VALUES (?)`, fmt.Sprintf("M2M Source #%d", i)); err != nil {
			log.Fatalf("insert m2m source: %v", err)
		}
	}
	for i := range M2M_TARGETS_COUNT {
		if _, err := tx.Exec(`INSERT INTO m2m_target_bench (name) VALUES (?)`, fmt.Sprintf("M2M Target #%d", i)); err != nil {
			log.Fatalf("insert m2m target: %v", err)
		}
	}
	for i := range M2M_SOURCES_COUNT {
		for j := range M2M_TARGETS_PER_SOURCE {
			if _, err := tx.Exec(`INSERT INTO m2m_through_bench (source_id, target_id) VALUES (?, ?)`, i+1, ((i+j)%M2M_TARGETS_COUNT)+1); err != nil {
				log.Fatalf("insert m2m through: %v", err)
			}
		}
	}
	for i := range COUNT {
		if _, err := tx.Exec(`INSERT INTO o2o_nt_target_bench (name) VALUES (?)`, fmt.Sprintf("O2O NT Target #%d", i)); err != nil {
			log.Fatalf("insert o2o target: %v", err)
		}
		if _, err := tx.Exec(`INSERT INTO o2o_nt_main_bench (title, target_id) VALUES (?, ?)`, fmt.Sprintf("O2O NT Main #%d", i), i+1); err != nil {
			log.Fatalf("insert o2o main: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		log.Fatalf("commit: %v", err)
	}

	benchDB, err = gorm.Open(sqlite.Dialector{Conn: benchSQL}, &gorm.Config{
		Logger:                 logger.Discard,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		log.Fatalf("gorm open: %v", err)
	}

	os.Exit(m.Run())
}

func bgCtx() context.Context { return context.Background() }
