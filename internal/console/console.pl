#!/usr/bin/env perl
#
# The tricky-ssh-server command terminal.
#
# Go starts this script, connects it to a loopback bridge, and sends the list
# of commands registered by the server. The script owns the keyboard, history,
# completion, and prompt; Go owns the command handlers. Press ":" to enter
# command mode. No Enter is needed to open it.
use strict;
use warnings;

use Getopt::Long qw(GetOptions);
use IO::Select;
use IO::Socket::INET;
use JSON::PP;

$| = 1;
$SIG{PIPE} = 'IGNORE';

my ($host, $port, $interactive_arg) = ('127.0.0.1', 0, 'false');
GetOptions(
    'host=s'        => \$host,
    'port=i'        => \$port,
    'interactive=s' => \$interactive_arg,
) or die "usage: console.pl --host HOST --port PORT --interactive BOOL\n";

my $token = $ENV{TRICKY_CONSOLE_TOKEN} // '';
if ($token eq '') {
    print STDERR "[console] missing bridge token\n";
    exit 0;
}

my $interactive = ($interactive_arg eq 'true' || $interactive_arg eq '1') ? 1 : 0;
my $json = JSON::PP->new->utf8;

my $sock = IO::Socket::INET->new(
    PeerHost => $host,
    PeerPort => $port,
    Proto    => 'tcp',
    Timeout  => 5,
);
if (!$sock) {
    print STDERR "[console] cannot reach the server bridge\n";
    exit 0;
}
$sock->autoflush(1);

my $saved_tty;
my $tty_raw = 0;

sub restore_tty {
    return if !$tty_raw;
    $tty_raw = 0;
    if (defined $saved_tty && length $saved_tty) {
        system('stty', $saved_tty);
    } else {
        system('stty', 'sane');
    }
}

sub enter_cbreak {
    return 0 if !$interactive;

    my $state = `stty -g 2>/dev/null`;
    if ($? != 0) {
        return 0;
    }
    chomp $state;
    return 0 if $state eq '';

    # One key at a time and no driver echo. ISIG is deliberately left on so
    # Ctrl+C still raises SIGINT and stops the server.
    if (system('stty', '-icanon', '-echo', 'min', '1', 'time', '0') != 0) {
        return 0;
    }

    $saved_tty = $state;
    $tty_raw   = 1;
    return 1;
}

$SIG{INT}  = sub { restore_tty(); exit 130; };
$SIG{TERM} = sub { restore_tty(); exit 143; };
$SIG{HUP}  = sub { restore_tty(); exit 129; };
END { restore_tty(); }

my @commands;

my $active     = 0;
my $line       = '';
my $cursor     = 0;
my $prompt     = ': ';
my @history;
my $hist_index = 0;
my $draft      = '';
my $next_id    = 1;

my $sock_buf  = '';
my $stdin_buf = '';
my $running   = 1;

sub send_msg {
    my ($message) = @_;
    my $encoded = $json->encode($message);
    print $sock $encoded, "\n";
}

sub update_commands {
    my ($list) = @_;
    @commands = ();
    return if ref($list) ne 'ARRAY';

    for my $command (@$list) {
        next if ref($command) ne 'HASH';
        my $name = $command->{name} // '';
        next if $name eq '';
        push @commands, $command;
    }
}

sub draw {
    return if !$interactive || !$active;
    my $back = length($line) - $cursor;
    print STDOUT "\r\x1b[2K", $prompt, $line;
    print STDOUT "\x1b[${back}D" if $back > 0;
}

sub clear_line {
    print STDOUT "\r\x1b[2K";
}

sub print_output {
    my ($text) = @_;
    return if !defined($text) || $text eq '';
    $text .= "\n" if $text !~ /\n\z/;

    clear_line() if $interactive && $active;
    print STDOUT $text;
    draw() if $interactive && $active;
}

sub open_mode {
    return if $active;
    $active     = 1;
    $line       = '';
    $cursor     = 0;
    $hist_index = scalar @history;
    $draft      = '';
    print STDOUT "\r\n" if $interactive;
    draw();
}

sub leave_mode {
    return if !$active;
    clear_line() if $interactive;
    $active = 0;
    $line   = '';
    $cursor = 0;
    print STDOUT "[console] leaving the command terminal; press : to open it again, Ctrl+C to stop the server\n";
}

sub add_history {
    my ($entry) = @_;
    return if $entry eq '';
    return if @history && $history[-1] eq $entry;
    push @history, $entry;
    shift @history while @history > 200;
}

sub help_text {
    my @lines;
    push @lines, "[console] press : to open the command terminal, Esc to leave it, Ctrl+C to stop the server";
    push @lines, sprintf('  %-24s %s', ':help',  'show this command list');
    push @lines, sprintf('  %-24s %s', ':clear', 'clear the terminal screen');
    push @lines, sprintf('  %-24s %s', ':exit',  'leave command mode (the server keeps running)');
    for my $command (sort { ($a->{name} // '') cmp ($b->{name} // '') } @commands) {
        next if ref($command) ne 'HASH';
        my $usage = ':' . ($command->{name} // '');
        $usage .= ' ' . $command->{usage} if defined($command->{usage}) && $command->{usage} ne '';
        push @lines, sprintf('  %-24s %s', $usage, $command->{summary} // '');
    }
    return join("\n", @lines) . "\n";
}

sub clear_screen {
    if ($interactive && $active) {
        print STDOUT "\r\x1b[2J\x1b[H";
        draw();
        return;
    }
    print STDOUT "\x1b[2J\x1b[H";
}

sub history_prev {
    return if !@history;
    if ($hist_index >= @history) {
        $draft = $line;
    }
    $hist_index-- if $hist_index > 0;
    $line   = $history[$hist_index];
    $cursor = length($line);
    draw();
}

sub history_next {
    return if $hist_index >= @history;
    $hist_index++;
    $line   = $hist_index >= @history ? $draft : $history[$hist_index];
    $cursor = length($line);
    draw();
}

sub candidate_names {
    my %names = (
        help  => 1,
        clear => 1,
        exit  => 1,
        quit  => 1,
        q     => 1,
    );
    for my $command (@commands) {
        next if ref($command) ne 'HASH';
        my $name = $command->{name};
        $names{$name} = 1 if defined $name && $name ne '';
        for my $alias (@{ $command->{aliases} // [] }) {
            $names{$alias} = 1 if defined $alias && $alias ne '';
        }
    }
    return sort keys %names;
}

sub complete {
    my $before = substr($line, 0, $cursor);
    return if $before =~ /\s/;

    my $after  = substr($line, $cursor);
    my $prefix = lc($before);
    my @matches = grep { index(lc($_), $prefix) == 0 } candidate_names();
    return if !@matches;

    if (@matches == 1) {
        $line   = $matches[0] . ' ' . $after;
        $cursor = length($matches[0]) + 1;
        draw();
        return;
    }

    my $common = $matches[0];
    for my $match (@matches[1 .. $#matches]) {
        while (index(lc($match), lc($common)) != 0) {
            $common = substr($common, 0, length($common) - 1);
            last if $common eq '';
        }
        last if $common eq '';
    }

    if (length($common) > length($before)) {
        $line   = $common . $after;
        $cursor = length($common);
        draw();
        return;
    }

    print_output('[console] ' . join(' ', @matches));
}

sub insert_char {
    my ($char) = @_;
    return if ord($char) < 32;
    substr($line, $cursor, 0, $char);
    $cursor++;
    draw();
}

sub backspace {
    return if $cursor == 0;
    substr($line, $cursor - 1, 1, '');
    $cursor--;
    draw();
}

sub delete_char {
    return if $cursor >= length($line);
    substr($line, $cursor, 1, '');
    draw();
}

sub move_cursor {
    my ($delta) = @_;
    $cursor += $delta;
    $cursor = 0 if $cursor < 0;
    $cursor = length($line) if $cursor > length($line);
    draw();
}

sub kill_before {
    $line   = substr($line, $cursor);
    $cursor = 0;
    draw();
}

sub kill_after {
    $line = substr($line, 0, $cursor);
    draw();
}

sub kill_word {
    my $start = $cursor;
    $start-- while $start > 0 && substr($line, $start - 1, 1) =~ /\s/;
    $start-- while $start > 0 && substr($line, $start - 1, 1) !~ /\s/;
    substr($line, $start, $cursor - $start, '');
    $cursor = $start;
    draw();
}

sub submit {
    my $raw = $line;
    $line       = '';
    $cursor     = 0;
    $hist_index = scalar @history;
    $draft      = '';
    print STDOUT "\n" if $interactive;

    my $command_line = $raw;
    $command_line =~ s/^\s+//;
    $command_line =~ s/\s+$//;
    add_history($command_line) if $command_line ne '';

    $command_line =~ s/^:+//;
    $command_line =~ s/^\s+//;

    if ($command_line eq '') {
        print_output(help_text());
        draw() if $interactive && $active;
        return;
    }

    my ($name, @args) = split(/\s+/, $command_line);
    my $lower = lc($name);

    if ($lower eq 'help' || $lower eq '?') {
        print_output(help_text());
    } elsif ($lower eq 'clear') {
        clear_screen();
    } elsif ($lower eq 'exit' || $lower eq 'quit' || $lower eq 'q') {
        if ($interactive) {
            leave_mode();
            return;
        }
        print_output("[console] the server keeps running; press Ctrl+C to stop it.\n");
    } else {
        send_msg({
            type => 'command',
            id   => $next_id++,
            name => $name,
            args => \@args,
        });
    }

    draw() if $interactive && $active;
}

sub handle_escape {
    my ($sequence) = @_;
    if ($sequence =~ /^\e\[A$/ || $sequence =~ /^\eOA$/) {
        history_prev();
    } elsif ($sequence =~ /^\e\[B$/ || $sequence =~ /^\eOB$/) {
        history_next();
    } elsif ($sequence =~ /^\e\[C$/ || $sequence =~ /^\eOC$/) {
        move_cursor(1);
    } elsif ($sequence =~ /^\e\[D$/ || $sequence =~ /^\eOD$/) {
        move_cursor(-1);
    } elsif ($sequence =~ /^\e\[H$/ || $sequence =~ /^\eOH$/ || $sequence =~ /^\e\[1~$/ || $sequence =~ /^\e\[7~$/) {
        $cursor = 0;
        draw();
    } elsif ($sequence =~ /^\e\[F$/ || $sequence =~ /^\eOF$/ || $sequence =~ /^\e\[4~$/ || $sequence =~ /^\e\[8~$/) {
        $cursor = length($line);
        draw();
    } elsif ($sequence =~ /^\e\[3~$/) {
        delete_char();
    }
}

sub read_more {
    my ($timeout) = @_;
    return '' if !defined fileno(STDIN);
    my $select = IO::Select->new(\*STDIN);
    return '' if !$select->can_read($timeout);
    my $buffer = '';
    my $count  = sysread(STDIN, $buffer, 4096);
    return '' if !defined($count) || $count == 0;
    return $buffer;
}

sub handle_bytes {
    my ($chunk) = @_;
    my $offset = 0;

    while ($offset < length($chunk)) {
        my $char = substr($chunk, $offset, 1);

        if ($char eq "\e") {
            my $rest = substr($chunk, $offset + 1);
            if ($rest eq '') {
                $chunk .= read_more(0.03);
                $rest = substr($chunk, $offset + 1);
            }

            if ($rest eq '') {
                leave_mode() if $active;
                $offset++;
                next;
            }

            my $next = substr($rest, 0, 1);
            if ($next eq '[' || $next eq 'O') {
                my $index = 1;
                while ($index < length($rest)) {
                    my $byte = substr($rest, $index, 1);
                    last if $byte =~ /[A-Za-z~]/;
                    $index++;
                }
                if ($index >= length($rest)) {
                    my $more = read_more(0.03);
                    if ($more ne '') {
                        $chunk .= $more;
                        next;
                    }
                }
                my $sequence = substr($rest, 0, $index + 1);
                handle_escape($sequence);
                $offset += 1 + length($sequence);
                next;
            }

            leave_mode() if $active;
            $offset++;
            next;
        }

        if (!$active) {
            open_mode() if $char eq ':';
            $offset++;
            next;
        }

        if ($char eq "\r" || $char eq "\n") {
            submit();
        } elsif ($char eq "\t") {
            complete();
        } elsif ($char eq "\x7f" || $char eq "\x08") {
            backspace();
        } elsif ($char eq "\x01") {
            $cursor = 0;
            draw();
        } elsif ($char eq "\x02") {
            move_cursor(-1);
        } elsif ($char eq "\x05") {
            $cursor = length($line);
            draw();
        } elsif ($char eq "\x06") {
            move_cursor(1);
        } elsif ($char eq "\x0b") {
            kill_after();
        } elsif ($char eq "\x0c") {
            clear_screen();
        } elsif ($char eq "\x15") {
            kill_before();
        } elsif ($char eq "\x17") {
            kill_word();
        } elsif (ord($char) >= 32) {
            insert_char($char);
        }

        $offset++;
    }
}

sub process_line {
    my ($raw) = @_;
    $raw =~ s/\r\z//;
    $raw =~ s/^\s+//;
    $raw =~ s/\s+$//;
    return if $raw eq '';
    $line   = $raw;
    $cursor = length($line);
    submit();
}

sub handle_message {
    my ($message) = @_;
    my $type = $message->{type} // '';

    if ($type eq 'init') {
        update_commands($message->{commands});
    } elsif ($type eq 'commands') {
        update_commands($message->{commands});
    } elsif ($type eq 'notify') {
        print_output($message->{text});
    } elsif ($type eq 'result') {
        print_output($message->{output});
    } elsif ($type eq 'shutdown') {
        $running = 0;
    }
}

sub read_socket {
    my $buffer = '';
    my $count  = sysread($sock, $buffer, 65536);
    return 0 if !defined($count) || $count == 0;

    $sock_buf .= $buffer;
    while ((my $index = index($sock_buf, "\n")) >= 0) {
        my $line = substr($sock_buf, 0, $index);
        substr($sock_buf, 0, $index + 1, '');
        $line =~ s/\r\z//;
        next if $line =~ /^\s*$/;
        my $message = eval { $json->decode($line) };
        next if ref($message) ne 'HASH';
        handle_message($message);
    }
    return 1;
}

send_msg({ type => 'hello', token => $token });

my $mode = 'lines';
if ($interactive) {
    if (enter_cbreak()) {
        $mode = 'keys';
    } else {
        $interactive = 0;
    }
}

my $select = IO::Select->new();
my $stdin_watched = defined fileno(STDIN) ? 1 : 0;
$select->add(\*STDIN) if $stdin_watched;
$select->add($sock);

while ($running) {
    my @ready = $select->can_read(0.2);
    for my $handle (@ready) {
        my $fd = fileno($handle);

        if ($stdin_watched && defined($fd) && $fd == fileno(STDIN)) {
            if ($mode eq 'keys') {
                my $buffer = '';
                my $count  = sysread(STDIN, $buffer, 4096);
                if (!defined($count) || $count == 0) {
                    $select->remove(\*STDIN);
                    $stdin_watched = 0;
                    # The keyboard went away; keep serving notifications.
                } else {
                    handle_bytes($buffer);
                }
            } else {
                my $buffer = '';
                my $count  = sysread(STDIN, $buffer, 4096);
                if (!defined($count) || $count == 0) {
                    process_line($stdin_buf) if length $stdin_buf;
                    $stdin_buf    = '';
                    $stdin_watched = 0;
                    $select->remove(\*STDIN);
                    # A pipe may close between commands. Keep the bridge
                    # connected so queued results and notifications are
                    # still delivered; the server shuts the console down
                    # when it exits.
                } else {
                    $stdin_buf .= $buffer;
                    while ((my $index = index($stdin_buf, "\n")) >= 0) {
                        my $line = substr($stdin_buf, 0, $index);
                        substr($stdin_buf, 0, $index + 1, '');
                        process_line($line);
                    }
                }
            }
            next;
        }

        if (defined fileno($sock) && defined($fd) && $fd == fileno($sock)) {
            if (!read_socket()) {
                $running = 0;
                last;
            }
        }
    }
}

restore_tty();
exit 0;
