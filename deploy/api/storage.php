<?php
// The SQLite file in which reports wait for the indexer, and in which the
// pace counts. The tables are made when they are missing, so a new file
// needs nothing.

declare(strict_types=1);

function database(array $config): PDO
{
    $db = new PDO('sqlite:' . $config['database'], null, null, [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_ASSOC,
    ]);
    $db->exec('PRAGMA busy_timeout = 5000');
    $db->exec('PRAGMA journal_mode = WAL');

    // Reports of held tokens that wait.
    $db->exec('CREATE TABLE IF NOT EXISTS hints (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        chain INTEGER NOT NULL,
        contract TEXT NOT NULL,
        token TEXT NOT NULL,
        time INTEGER NOT NULL,
        UNIQUE (chain, contract, token)
    )');
    // Every report removes what is past its time; without an index on the
    // time that is a read of the whole table per request.
    $db->exec('CREATE INDEX IF NOT EXISTS hints_time ON hints (time)');

    // What the pace counts: one row per request, under the name of its
    // visitor.
    $db->exec('CREATE TABLE IF NOT EXISTS pace (
        counted TEXT NOT NULL,
        time INTEGER NOT NULL
    )');
    $db->exec('CREATE INDEX IF NOT EXISTS pace_counted ON pace (counted, time)');
    $db->exec('CREATE INDEX IF NOT EXISTS pace_time ON pace (time)');
    return $db;
}
