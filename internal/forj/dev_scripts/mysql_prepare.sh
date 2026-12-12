set -eu
if command -v mariadb >/dev/null 2>&1; then
    client=mariadb
elif command -v mysql >/dev/null 2>&1; then
    client=mysql
else
    printf '%s\n' 'Neither mariadb nor mysql client is available' >&2
    exit 127
fi
export MYSQL_PWD="${MARIADB_ROOT_PASSWORD-${MYSQL_ROOT_PASSWORD?Set MARIADB_ROOT_PASSWORD or MYSQL_ROOT_PASSWORD}}"
user="${MARIADB_USER-${MYSQL_USER?Set MARIADB_USER or MYSQL_USER}}"
# Only the authenticated readiness check may ask Go to retry (EX_TEMPFAIL).
networking=$("$client" --protocol=socket --connect-timeout=1 -uroot --batch --skip-column-names -e 'SELECT @@skip_networking') || exit 75
if [ "$networking" != 0 ]; then
    printf '%s\n' 'MySQL/MariaDB initialization server is still active' >&2
    exit 75
fi
# One connection applies all grants and propagates the client's first SQL error.
{
    for db in "$@"; do
        printf 'CREATE DATABASE IF NOT EXISTS `%s`;\n' "$db"
        printf "GRANT ALL PRIVILEGES ON \`%s\`.* TO '%s'@'%%';\n" "$db" "$user"
    done
    printf 'FLUSH PRIVILEGES;\n'
} | "$client" --protocol=socket -uroot || exit 1
