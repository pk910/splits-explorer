import {
  AccountDataSourceBase,
  BalanceDataSource,
  ChildAccountEventsDataSource,
  EntityDataSource,
  InterfaceAccountDataSource,
  InterfaceDataSource,
  SplitRecipientsDataSource,
  UpstreamLiquidSplitDataSource,
  ChildEntityDataSource,
} from './resolvers/loaders/data_source'

export const getApolloServerContext = async () => {
  const splitsDataSource = new AccountDataSourceBase('split')
  const splitsV2DataSource = new AccountDataSourceBase('splitV2')
  const splitsV2o1DataSource = new AccountDataSourceBase('splitV2o1')
  const splitsV2o2DataSource = new AccountDataSourceBase('splitV2o2')
  const usersDataSource = new AccountDataSourceBase('user')
  const vestingDataSource = new AccountDataSourceBase('vesting')
  const waterfallDataSource = new AccountDataSourceBase('waterfall')
  const liquidSplitDataSource = new AccountDataSourceBase('liquidSplit')
  const swapperDataSource = new AccountDataSourceBase('swapper')
  const passThroughWalletDataSource = new AccountDataSourceBase(
    'passThroughWallet',
  )

  return {
    dataSources: {
      splits: new InterfaceAccountDataSource([
        splitsDataSource,
        splitsV2DataSource,
        splitsV2o1DataSource,
        splitsV2o2DataSource,
      ]),
      accounts: new InterfaceAccountDataSource([
        splitsDataSource,
        splitsV2DataSource,
        splitsV2o1DataSource,
        splitsV2o2DataSource,
        usersDataSource,
        vestingDataSource,
        waterfallDataSource,
        liquidSplitDataSource,
        swapperDataSource,
        passThroughWalletDataSource,
      ]),
      oracles: new InterfaceDataSource([
        new EntityDataSource('uniswapV3twapOracles'),
        new EntityDataSource('chainlinkOracles'),
        new EntityDataSource('unknownOracles'),
      ]),
      balances: {
        distributions: new BalanceDataSource('tokenDistributions'),
        contractWithdrawals: new BalanceDataSource(
          'contractAccountWithdrawals',
        ),
        contractBalances: new BalanceDataSource('contractAccountBalances'),
        contractEarnings: new BalanceDataSource('contractAccountEarnings'),
      },
      tokens: new EntityDataSource('tokens'),
      warehouseWithdrawConfigs: new ChildEntityDataSource(
        'warehouseWithdrawConfigs',
      ),
      split: {
        liquidSplit: new UpstreamLiquidSplitDataSource(),
        splitRecipients: new SplitRecipientsDataSource(),
      },
      events: new EntityDataSource('accountEvents'),
      childEvents: new ChildAccountEventsDataSource(),
    },
  }
}
