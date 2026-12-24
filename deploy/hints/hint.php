<?php
// Receiver of visitors' reports that a contract holds a token.
//
// A page of the site posts {"chain", "contract", "tokens"} to /hint. The
// reports wait in an SQLite file until the indexer fetches them (GET
// /hints), checks each on chain and removes what it took (POST /hints/ack).
// A report is a claim: this script stores it and decides nothing. It holds
// no credentials of the store and makes no outbound request.
//
// It answers a well-formed report with 204 whether the report was new,
// known or dropped, so that the answer says nothing about the store.
//
// Configuration: the PHP file named by the environment variable
// SPLITS_HINTS_CONFIG, or config.php next to this script. See
// config.example.php. Without a readable configuration every request is
// refused.

declare(strict_types=1);

const MAX_BODY = 8192;
const MAX_TOKENS = 50;

function answer(int $status, ?array $body = null, array $headers = []): never
{
    http_response_code($status);
    header('Cache-Control: no-store');
    foreach ($headers as $name => $value) {
        header($name . ': ' . $value);
    }
    if ($body !== null) {
        header('Content-Type: application/json');
        echo json_encode($body, JSON_UNESCAPED_SLASHES);
    }
    exit;
}

function config(): array
{
    $path = getenv('SPLITS_HINTS_CONFIG') ?: __DIR__ . '/config.php';
    $config = is_readable($path) ? require $path : null;
    foreach (['database', 'chains', 'token', 'salt'] as $key) {
        if (!is_array($config) || empty($config[$key])) {
            answer(503);
        }
    }
    // The placeholder of the example must not open the queue to anyone.
    if (!is_string($config['token']) || strlen($config['token']) < 32
        || !is_string($config['salt']) || strlen($config['salt']) < 16) {
        answer(503);
    }
    return $config + [
        'pace_requests' => 20,
        'pace_seconds' => 600,
        'max_queue' => 20000,
        'max_age_days' => 14,
    ];
}

function database(array $config): PDO
{
    $db = new PDO('sqlite:' . $config['database'], null, null, [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_ASSOC,
    ]);
    $db->exec('PRAGMA busy_timeout = 5000');
    $db->exec('PRAGMA journal_mode = WAL');
    $db->exec('CREATE TABLE IF NOT EXISTS hints (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        chain INTEGER NOT NULL,
        contract TEXT NOT NULL,
        token TEXT NOT NULL,
        time INTEGER NOT NULL,
        UNIQUE (chain, contract, token)
    )');
    $db->exec('CREATE TABLE IF NOT EXISTS callers (
        caller TEXT NOT NULL,
        time INTEGER NOT NULL
    )');
    $db->exec('CREATE INDEX IF NOT EXISTS callers_caller ON callers (caller, time)');
    // Every report removes what is past its time; without these that is a
    // read of the whole table per request.
    $db->exec('CREATE INDEX IF NOT EXISTS callers_time ON callers (time)');
    $db->exec('CREATE INDEX IF NOT EXISTS hints_time ON hints (time)');
    return $db;
}

// A JSON body of at most MAX_BODY bytes that holds an object.
function body(): array
{
    $type = strtolower(trim(explode(';', $_SERVER['CONTENT_TYPE'] ?? '')[0]));
    if ($type !== 'application/json') {
        answer(415);
    }
    if ((int) ($_SERVER['CONTENT_LENGTH'] ?? 0) > MAX_BODY) {
        answer(413);
    }
    $raw = file_get_contents('php://input', false, null, 0, MAX_BODY + 1);
    if ($raw === false || strlen($raw) > MAX_BODY) {
        answer(413);
    }
    $body = json_decode($raw, true, 4);
    if (!is_array($body) || array_is_list($body)) {
        answer(400);
    }
    return $body;
}

// An address as 0x and 40 hex digits, in lower case, or null.
function address(mixed $value): ?string
{
    if (!is_string($value) || preg_match('/^0x[0-9a-fA-F]{40}$/D', $value) !== 1) {
        return null;
    }
    return strtolower($value);
}

function requireIndexer(array $config): void
{
    $given = $_SERVER['HTTP_AUTHORIZATION'] ?? '';
    if (!hash_equals('Bearer ' . $config['token'], $given)) {
        answer(403);
    }
}

// POST /hint: a visitor's report.
function report(array $config): never
{
    $body = body();
    $chain = $body['chain'] ?? null;
    $contract = address($body['contract'] ?? null);
    $tokens = $body['tokens'] ?? null;

    if (!is_int($chain) || !in_array($chain, $config['chains'], true) || $contract === null
        || !is_array($tokens) || !array_is_list($tokens)
        || count($tokens) < 1 || count($tokens) > MAX_TOKENS) {
        answer(400);
    }
    $addresses = [];
    foreach ($tokens as $token) {
        $token = address($token);
        if ($token === null) {
            answer(400);
        }
        $addresses[$token] = true;
    }

    $db = database($config);
    $now = time();
    // The address of the caller is kept only as a salted hash, and only
    // for as long as the pace looks back.
    $caller = hash('sha256', $config['salt'] . '|' . ($_SERVER['REMOTE_ADDR'] ?? ''));

    $db->exec('BEGIN IMMEDIATE');
    try {
        $db->prepare('DELETE FROM callers WHERE time < ?')->execute([$now - $config['pace_seconds']]);
        $db->prepare('DELETE FROM hints WHERE time < ?')->execute([$now - $config['max_age_days'] * 86400]);

        $seen = $db->prepare('SELECT COUNT(*), MIN(time) FROM callers WHERE caller = ?');
        $seen->execute([$caller]);
        [$count, $oldest] = $seen->fetch(PDO::FETCH_NUM);
        if ((int) $count >= $config['pace_requests']) {
            $db->exec('COMMIT');
            answer(429, null, ['Retry-After' => (string) max(1, (int) $oldest + $config['pace_seconds'] - $now)]);
        }
        $db->prepare('INSERT INTO callers (caller, time) VALUES (?, ?)')->execute([$caller, $now]);

        $room = $config['max_queue'] - (int) $db->query('SELECT COUNT(*) FROM hints')->fetchColumn();
        $insert = $db->prepare('INSERT OR IGNORE INTO hints (chain, contract, token, time) VALUES (?, ?, ?, ?)');
        foreach (array_keys($addresses) as $token) {
            if ($room <= 0) {
                break;
            }
            $insert->execute([$chain, $contract, $token, $now]);
            $room -= $insert->rowCount();
        }
        $db->exec('COMMIT');
    } catch (Throwable $failure) {
        $db->exec('ROLLBACK');
        throw $failure;
    }
    answer(204);
}

// GET /hints?after=<id>&limit=<n>: the queue, for the indexer.
function listing(array $config): never
{
    requireIndexer($config);
    $after = filter_var($_GET['after'] ?? '0', FILTER_VALIDATE_INT, ['options' => ['min_range' => 0]]);
    $limit = filter_var($_GET['limit'] ?? '500', FILTER_VALIDATE_INT, ['options' => ['min_range' => 1, 'max_range' => 1000]]);
    if ($after === false || $limit === false) {
        answer(400);
    }
    $rows = database($config)->prepare('SELECT id, chain, contract, token, time FROM hints WHERE id > ? ORDER BY id LIMIT ?');
    $rows->execute([$after, $limit]);
    answer(200, ['hints' => $rows->fetchAll()]);
}

// POST /hints/ack {"upto": <id>}: the indexer has taken everything up to id.
function acknowledge(array $config): never
{
    requireIndexer($config);
    $upto = body()['upto'] ?? null;
    if (!is_int($upto) || $upto < 0) {
        answer(400);
    }
    $db = database($config);
    $db->exec('BEGIN IMMEDIATE');
    try {
        $db->prepare('DELETE FROM hints WHERE id <= ?')->execute([$upto]);
        $db->exec('COMMIT');
    } catch (Throwable $failure) {
        $db->exec('ROLLBACK');
        throw $failure;
    }
    answer(204);
}

try {
    $config = config();
    $path = rtrim((string) parse_url($_SERVER['REQUEST_URI'] ?? '', PHP_URL_PATH), '/');
    $method = $_SERVER['REQUEST_METHOD'] ?? '';
    $routes = [
        '/hint' => ['POST', 'report'],
        '/hints' => ['GET', 'listing'],
        '/hints/ack' => ['POST', 'acknowledge'],
    ];
    if (!isset($routes[$path])) {
        answer(404);
    }
    if ($method !== $routes[$path][0]) {
        answer(405, null, ['Allow' => $routes[$path][0]]);
    }
    $routes[$path][1]($config);
} catch (Throwable $failure) {
    error_log('splits hints: ' . $failure->getMessage());
    answer(500);
}
