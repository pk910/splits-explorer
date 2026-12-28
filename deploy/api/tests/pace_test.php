<?php
// Checks of how visitors are counted. Run it from the command line; it
// needs no web server and keeps its counts in memory:
//
//   php deploy/api/tests/pace_test.php

declare(strict_types=1);

require __DIR__ . '/../storage.php';
require __DIR__ . '/../pace.php';

$failed = 0;
function check(string $what, mixed $got, mixed $want): void
{
    global $failed;
    if ($got !== $want) {
        $failed++;
        fwrite(STDERR, "FAIL $what: got " . var_export($got, true) . ', want ' . var_export($want, true) . "\n");
    }
}

$config = ['salt' => 'a salt of the tests', 'database' => ':memory:'];
function visitor(string $address): string
{
    global $config;
    $_SERVER['REMOTE_ADDR'] = $address;
    return paceVisitor($config);
}

$four = visitor('192.0.2.7');
check('the same address is the same visitor', visitor('192.0.2.7'), $four);
check('another address is another visitor', visitor('192.0.2.8') === $four, false);
check('an IPv4 address written as IPv6 is the same visitor', visitor('::ffff:192.0.2.7'), $four);
check('the name does not hold the address', str_contains($four, '192'), false);
check('the name is a hash', strlen($four), 64);

$six = visitor('2001:db8:1:2::1');
check('the same /64 is the same visitor', visitor('2001:db8:1:2:ffff:ffff:ffff:ffff'), $six);
check('another /64 is another visitor', visitor('2001:db8:1:3::1') === $six, false);

$db = database($config);
$now = 1798416000;
check('nothing counted, nothing to wait for', paceOver($db, 'somebody', $now, 600, 1), null);
for ($i = 0; $i < 3; $i++) {
    paceCount($db, 'somebody', $now + $i);
}
check('below the number', paceOver($db, 'somebody', $now + 10, 600, 4), null);
check('at the number: until the oldest is as old as the span', paceOver($db, 'somebody', $now + 10, 600, 3), 590);
check('another name is not held up', paceOver($db, 'somebody else', $now + 10, 600, 1), null);
check('what is older than the span does not count', paceOver($db, 'somebody', $now + 601, 600, 3), null);
paceForget($db, $now + 2);
check('what is past its time is forgotten', (int) $db->query('SELECT COUNT(*) FROM pace')->fetchColumn(), 1);

echo $failed === 0 ? "ok\n" : "$failed failed\n";
exit($failed === 0 ? 0 : 1);
