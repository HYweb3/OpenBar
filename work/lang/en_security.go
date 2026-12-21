package lang

func init() {
	for zh, enText := range map[string]string{
		"密钥只保存在本机，不随图表配置导出或同步。":                           "Keys stay on this machine, outside chart exports and sync.",
		"安全提醒：请只使用没有提币权限的交易或只读 API Key，并在交易所为它绑定 IP 白名单。": "Security: use only trade or read-only API keys without withdrawal permission, and bind them to an IP allowlist on the exchange.",
		"本地明文存储（0600 权限）：本机没有可用的系统凭据库，密钥保存在只有你能读取的账户文件中":  "Local plaintext storage (0600): no system credential store is available, so keys are kept in an account file only you can read",
		"凭据保存在系统钥匙串（macOS Keychain）":                      "Credentials are kept in the system Keychain (macOS Keychain)",
		"凭据经 Windows 数据保护（DPAPI）加密保存":                     "Credentials are encrypted with Windows Data Protection (DPAPI)",
		"凭据保存在系统密钥环（Secret Service）":                      "Credentials are kept in the system keyring (Secret Service)",
		"凭据保存在系统凭据库":                                      "Credentials are kept in the system credential store",
		"删除账户":                                            "Delete account",
		"这个账户还没有保存":                                       "This account has not been saved yet",
		"再点一次「删除账户」，删除此账户及其保存的密钥":                         "Click “Delete account” again to delete this account and its saved keys",
		"账户及其密钥已删除":                                       "Account and its keys deleted",
	} {
		en[zh] = enText
	}
}
