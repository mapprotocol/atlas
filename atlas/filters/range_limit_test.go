package filters

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/mapprotocol/atlas/consensus/consensustest"
	"github.com/mapprotocol/atlas/core/chain"
	"github.com/mapprotocol/atlas/core/rawdb"
	"github.com/mapprotocol/atlas/core/types"
	"github.com/mapprotocol/atlas/params"
)

// Tests that the "pending" and "latest" tags are resolved to the chain head
// before the block range limit is enforced, so they can neither bypass the
// limit nor make the filter walk the whole chain.
func TestRangeLimitSpecialBlockNumbers(t *testing.T) {
	var (
		db      = rawdb.NewMemoryDatabase()
		backend = &testBackend{db: db}
		key, _  = crypto.HexToECDSA("b71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291")
		addr    = crypto.PubkeyToAddress(key.PublicKey)
	)
	defer db.Close()

	// 1000 blocks with one log in blocks 2, 3, 999 and 1000.
	genesis := chain.GenesisBlockForTesting(db, addr, big.NewInt(1000000))
	blocks, receipts := chain.GenerateChain(params.TestChainConfig, genesis, consensustest.NewFaker(), db, 1000, func(i int, gen *chain.BlockGen) {
		switch i {
		case 1, 2, 998, 999:
			receipt := types.NewReceipt(nil, false, 0)
			receipt.Logs = []*types.Log{{Address: addr}}
			gen.AddUncheckedReceipt(receipt)
			gen.AddUncheckedTx(types.NewTransaction(uint64(i), common.HexToAddress("0x1"), big.NewInt(1), 1, big.NewInt(1), nil))
		}
	})
	for i, block := range blocks {
		rawdb.WriteBlock(db, block)
		rawdb.WriteCanonicalHash(db, block.Hash(), block.NumberU64())
		rawdb.WriteHeadBlockHash(db, block.Hash())
		rawdb.WriteReceipts(db, block.Hash(), block.NumberU64(), receipts[i])
	}

	var (
		latest  = rpc.LatestBlockNumber.Int64()
		pending = rpc.PendingBlockNumber.Int64()
	)
	for _, tt := range []struct {
		name       string
		begin, end int64
		limit      uint64
		wantLogs   int    // logs expected when no error
		wantErr    string // substring of the expected error
	}{
		{"0 to latest exceeds limit", 0, latest, 100, 0, "exceed maximum block range"},
		{"0 to pending exceeds limit", 0, pending, 100, 0, "exceed maximum block range"},
		{"pending to latest is the head only", pending, latest, 100, 1, ""},
		{"pending to pending is the head only", pending, pending, 100, 1, ""},
		{"latest to pending is the head only", latest, pending, 100, 1, ""},
		{"900 to pending within limit", 900, pending, 100, 2, ""},
		{"explicit begin after end", 500, 400, 100, 0, "invalid block range"},
		// Clients polling for the next block before it is mined get no logs, not an error.
		{"poll head+1 to latest", 1001, latest, 100, 0, ""},
		{"poll head+1 to pending", 1001, pending, 100, 0, ""},
		{"poll head+1 beyond head", 1001, 1100, 100, 0, ""},
		{"begin far after head", 2000, latest, 100, 0, ""},
		{"range past head is clamped to head", 990, 1500, 100, 2, ""},
		{"no limit: pending to latest is the head only", pending, latest, 0, 1, ""},
		{"no limit: 0 to pending is the whole chain", 0, pending, 0, 4, ""},
	} {
		filter := NewRangeFilter(backend, tt.begin, tt.end, []common.Address{addr}, nil, tt.limit)
		logs, err := filter.Logs(context.Background())
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: have err %v, want %q", tt.name, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tt.name, err)
			continue
		}
		if len(logs) != tt.wantLogs {
			t.Errorf("%s: have %d logs, want %d", tt.name, len(logs), tt.wantLogs)
		}
	}
}
