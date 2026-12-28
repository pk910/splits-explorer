<?php
// Everything a browser or the indexer sends to the site, under /api/. This
// is the one script the web server hands a request to; it reads the
// configuration, finds what the path names and leaves the rest to the file
// that knows it:
//
//   reports.php   visitors' reports that a contract holds a token
//   pace.php      how many requests a visitor may send
//   storage.php   the SQLite file the reports wait in until the indexer
//                 has them
//
// What a browser sends is a claim. The script stores it and decides
// nothing; the indexer fetches it and checks it. The script holds no
// credentials of the store and makes no outbound request.
//
// Configuration: the PHP file named by the environment variable
// SPLITS_API_CONFIG, or config.php next to this script. See
// config.example.php. Without a readable configuration every request is
// refused.

declare(strict_types=1);

require __DIR__ . '/storage.php';
require __DIR__ . '/pace.php';
require __DIR__ . '/reports.php';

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
    $path = getenv('SPLITS_API_CONFIG') ?: __DIR__ . '/config.php';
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
    return $config + REPORT_DEFAULTS;
}

// A JSON body of at most $max bytes that holds an object.
function body(int $max): array
{
    $type = strtolower(trim(explode(';', $_SERVER['CONTENT_TYPE'] ?? '')[0]));
    if ($type !== 'application/json') {
        answer(415);
    }
    if ((int) ($_SERVER['CONTENT_LENGTH'] ?? 0) > $max) {
        answer(413);
    }
    $raw = file_get_contents('php://input', false, null, 0, $max + 1);
    if ($raw === false || strlen($raw) > $max) {
        answer(413);
    }
    $body = json_decode($raw, true, 4);
    if (!is_array($body) || array_is_list($body)) {
        answer(400);
    }
    return $body;
}

// Refuses whoever does not send the token of the indexer.
function requireIndexer(array $config): void
{
    $given = $_SERVER['HTTP_AUTHORIZATION'] ?? '';
    if (!hash_equals('Bearer ' . $config['token'], $given)) {
        answer(403);
    }
}

try {
    $config = config();
    $path = rtrim((string) parse_url($_SERVER['REQUEST_URI'] ?? '', PHP_URL_PATH), '/');
    $method = $_SERVER['REQUEST_METHOD'] ?? '';
    $routes = [
        '/api/hint' => ['POST', 'reportWrite'],
        '/api/hints' => ['GET', 'reportListing'],
        '/api/hints/ack' => ['POST', 'reportAcknowledge'],
    ];
    if (!isset($routes[$path])) {
        answer(404);
    }
    if ($method !== $routes[$path][0]) {
        answer(405, null, ['Allow' => $routes[$path][0]]);
    }
    $routes[$path][1]($config);
} catch (Throwable $failure) {
    error_log('splits api: ' . $failure->getMessage());
    answer(500);
}
