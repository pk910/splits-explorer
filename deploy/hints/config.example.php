<?php
// Configuration of the hint receiver. Copy it outside the document root,
// next to the database, readable by the web server's user only, and name it
// in SPLITS_HINTS_CONFIG (or put it next to hint.php as config.php).

return [
    // The SQLite file. Its directory must be writable by the web server's
    // user (SQLite writes files next to it) and outside the document root.
    'database' => '/var/lib/splits-hints/hints.sqlite',

    // The mainnet chains of the site: reports for any other id are refused.
    'chains' => [1, 10, 56, 100, 137, 8453, 42161, 7777777],

    // What the indexer sends as "Authorization: Bearer ..." to read and
    // empty the queue. At least 32 characters; the same value goes into
    // the indexer's environment. The receiver refuses every request while
    // this is shorter.
    'token' => 'REPLACE',

    // Mixed into the hash that stands for a caller's address while the
    // pace looks back. Any random string of at least 16 characters.
    'salt' => 'REPLACE',

    // A caller may send this many reports in this many seconds.
    'pace_requests' => 20,
    'pace_seconds' => 600,

    // Reports beyond this many waiting ones are dropped, and waiting ones
    // older than this are removed.
    'max_queue' => 20000,
    'max_age_days' => 14,
];
