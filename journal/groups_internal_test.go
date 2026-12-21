package journal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestApplyGroups(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want [][]int
	}{
		{name: "empty", keys: nil, want: [][]int{}},
		{
			name: "independent heads",
			keys: []string{"v1/1/a/aa", "v1/1/a/bb", "v1/1/a/cc"},
			want: [][]int{{0}, {1}, {2}},
		},
		{
			name: "chunks stay in front of their head",
			keys: []string{
				"v1/1/a/aa/e/000000", "v1/1/a/aa/s/000000", "v1/1/a/aa",
				"v1/1/a/bb",
				"v1/1/reg/contracts/000000", "v1/1/reg/contracts",
			},
			want: [][]int{{0, 1, 2}, {3}, {4, 5}},
		},
		{
			name: "a chunk without its head is on its own",
			keys: []string{"v1/1/a/aa/e/000000", "v1/1/a/aa/e/000001"},
			want: [][]int{{0}, {1}},
		},
		{
			name: "a shared text prefix is not a parent",
			keys: []string{"v1/1/a/aa", "v1/1/a/aabb", "v1/1/reg/tokens", "v1/1/reg/tokens2"},
			want: [][]int{{0}, {1}, {2}, {3}},
		},
		{
			name: "head listed before its chunk still shares the group",
			keys: []string{"v1/1/a/aa", "v1/1/a/bb", "v1/1/a/aa/r/000000"},
			want: [][]int{{0, 2}, {1}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mutations := make([]Mutation, 0, len(test.keys))
			for _, key := range test.keys {
				mutations = append(mutations, Mutation{Op: OpReplace, Key: key})
			}

			assert.Equal(t, test.want, applyGroups(mutations))
		})
	}
}
