<?php
// Configuration of what the site takes under /api/. Copy it next to
// index.php as config.php, or anywhere else and name it in
// SPLITS_API_CONFIG; never below the document root. Readable by the web
// server's user only.

return [
    // The SQLite file. The script creates it. Its directory must exist, be
    // writable by the web server's user (SQLite writes its journal files
    // next to the database) and be outside the document root.
    'database' => '/path/to/a/writable/directory/api.sqlite',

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
