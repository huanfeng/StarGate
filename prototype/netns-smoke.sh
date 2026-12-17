set -e
ip link set lo up
export PGM_DATA=/tmp/pgm-smoke.json
P=./bin/pgm
$P set runtime_dir /tmp/pgm-run
$P rules apply
nft list table inet pgm | head -5
ip rule show | grep fwmark
ip route show table 100
$P status | grep nft
$P rules clear
! nft list table inet pgm 2>/dev/null
! ip rule show | grep -q fwmark
echo SMOKE_OK
