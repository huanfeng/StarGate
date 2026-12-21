set -e
ip link set lo up
export STARGATE_DATA=/tmp/stargate-smoke.json
P=./bin/stargate
$P set runtime_dir /tmp/stargate-run
$P rules apply
nft list table inet stargate | head -5
ip rule show | grep fwmark
ip route show table 100
$P status | grep nft
$P rules clear
! nft list table inet stargate 2>/dev/null
! ip rule show | grep -q fwmark
echo SMOKE_OK
