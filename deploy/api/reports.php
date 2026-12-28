<?php
// Visitors' reports that a contract holds a token.
//
// A page of the site posts {"chain", "contract", "tokens"} to /api/hint.
// The reports wait until the indexer fetches them (GET /api/hints), checks
// each on chain and removes what it took (POST /api/hints/ack).
//
// A well-formed report is answered with 204 whether it was new, known or
// dropped, so that the answer says nothing about the store.

declare(strict_types=1);

const REPORT_MAX_BODY = 8192;
const REPORT_MAX_TOKENS = 50;
const REPORT_DEFAULTS = [
    'pace_requests' => 20,
    'pace_seconds' => 600,
    'max_queue' => 20000,
    'max_age_days' => 14,
];

// An address as 0x and 40 hex digits, in lower case, or null.
function reportAddress(mixed $value): ?string
{
    if (!is_string($value) || preg_match('/^0x[0-9a-fA-F]{40}$/D', $value) !== 1) {
        return null;
    }
    return strtolower($value);
}

// POST /api/hint: a visitor's report.
function reportWrite(array $config): never
{
    $body = body(REPORT_MAX_BODY);
    $chain = $body['chain'] ?? null;
    $contract = reportAddress($body['contract'] ?? null);
    $tokens = $body['tokens'] ?? null;

    if (!is_int($chain) || !in_array($chain, $config['chains'], true) || $contract === null
        || !is_array($tokens) || !array_is_list($tokens)
        || count($tokens) < 1 || count($tokens) > REPORT_MAX_TOKENS) {
        answer(400);
    }
    $addresses = [];
    foreach ($tokens as $token) {
        $token = reportAddress($token);
        if ($token === null) {
            answer(400);
        }
        $addresses[$token] = true;
    }

    $db = database($config);
    $now = time();
    $visitor = paceVisitor($config);

    $db->exec('BEGIN IMMEDIATE');
    try {
        paceForget($db, $now - $config['pace_seconds']);
        $db->prepare('DELETE FROM hints WHERE time < ?')->execute([$now - $config['max_age_days'] * 86400]);

        $wait = paceOver($db, $visitor, $now, $config['pace_seconds'], $config['pace_requests']);
        if ($wait !== null) {
            $db->exec('COMMIT');
            answer(429, null, ['Retry-After' => (string) $wait]);
        }
        paceCount($db, $visitor, $now);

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

// GET /api/hints?after=<id>&limit=<n>: the queue, for the indexer.
function reportListing(array $config): never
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

// POST /api/hints/ack {"upto": <id>}: the indexer has taken everything up
// to id.
function reportAcknowledge(array $config): never
{
    requireIndexer($config);
    $upto = body(REPORT_MAX_BODY)['upto'] ?? null;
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
