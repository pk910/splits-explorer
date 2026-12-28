<?php
// How many requests a visitor may send. A request is counted under the
// name of its visitor: a salted hash of the address, so that no address
// is kept, and nothing is kept for longer than the pace looks back.

declare(strict_types=1);

// The name a visitor is counted by: the address, of an IPv6 address its
// /64, which is what one visitor has.
function paceVisitor(array $config): string
{
    $address = (string) ($_SERVER['REMOTE_ADDR'] ?? '');
    $packed = @inet_pton($address);
    if ($packed !== false && strlen($packed) === 16) {
        $address = str_starts_with($packed, str_repeat("\0", 10) . "\xff\xff")
            ? inet_ntop(substr($packed, 12))
            : inet_ntop(substr($packed, 0, 8) . str_repeat("\0", 8)) . '/64';
    }
    return hash('sha256', $config['salt'] . '|' . $address);
}

// Forgets what was counted before a time.
function paceForget(PDO $db, int $before): void
{
    $db->prepare('DELETE FROM pace WHERE time < ?')->execute([$before]);
}

// How long, in seconds, until the oldest of the requests counted under a
// name within a span is as old as the span, if there are at least so
// many; else null.
function paceOver(PDO $db, string $counted, int $now, int $span, int $most): ?int
{
    $rows = $db->prepare('SELECT COUNT(*), MIN(time) FROM pace WHERE counted = ? AND time > ?');
    $rows->execute([$counted, $now - $span]);
    [$count, $oldest] = $rows->fetch(PDO::FETCH_NUM);
    return (int) $count >= $most ? max(1, (int) $oldest + $span - $now) : null;
}

// Counts a request under a name.
function paceCount(PDO $db, string $counted, int $now): void
{
    $db->prepare('INSERT INTO pace (counted, time) VALUES (?, ?)')->execute([$counted, $now]);
}
