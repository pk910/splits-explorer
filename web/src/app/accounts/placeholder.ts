// The static export contains every /accounts/[account]/... route exactly
// once, built for this parameter value. The web server answers
// /accounts/<address>/... with those files (deploy/apache in the repository root), and the page
// takes the address from the URL instead (account-route.tsx).
export const ACCOUNT_PLACEHOLDER = '_'
