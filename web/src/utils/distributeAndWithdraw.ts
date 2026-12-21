export const distributeAndWithdrawAbi = [
  {
    inputs: [
      { internalType: 'address', name: 'split', type: 'address' },
      { internalType: 'address[]', name: 'accounts', type: 'address[]' },
      {
        internalType: 'uint32[]',
        name: 'percentAllocations',
        type: 'uint32[]',
      },
      { internalType: 'uint32', name: 'distributorFee', type: 'uint32' },
      { internalType: 'address', name: 'distributorAddress', type: 'address' },
      { internalType: 'uint256', name: 'shouldDistributeETH', type: 'uint256' },
      {
        internalType: 'contract ERC20[]',
        name: 'erc20Tokens',
        type: 'address[]',
      },
    ],
    name: 'distributeAndWithdrawForAll',
    outputs: [],
    stateMutability: 'nonpayable',
    type: 'function',
  },
  {
    inputs: [],
    name: 'splitMain',
    outputs: [
      { internalType: 'contract ISplitMain', name: '', type: 'address' },
    ],
    stateMutability: 'view',
    type: 'function',
  },
] as const
