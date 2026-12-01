package gitleaksrules

// placeholderValues are the values that the gk password rules do not report:
// words that stand for a password, masks, variable references, template
// fields, paths, and the code that names a password instead of holding one
// (an environment variable name, a field, a type). Measured on 143 local
// repositories, these were most of what the rules reported otherwise.
var placeholderValues = []string{
	"(?i)^(?:password|passwd|pass|pwd|changeme|change[-_]?me|example|secret|sample|dummy|test|null|none|nil|true|false|required|placeholder|redacted|hidden|masked|x{3,}|\\*{3,}|\\.{3,})[,;)]?$",
	"(?i)^(?:your|my|enter|insert|replace)[-_ ]?(?:own[-_ ]?)?(?:password|passwd|pass|pwd|secret)(?:[-_ ]?here)?[,;)]?$|(?i)^your[-_]",
	"^/",
	"\\$\\{|\\{\\{|%\\(|^\\$[A-Za-z_]|^%[A-Za-z_]+%$|^<.*>$|^\\[.*\\]$|^\\{|^\\?",
	// An environment variable name or a constant: capitals with an
	// underscore, as ROOT1234 alone can be a password.
	"^[A-Z][A-Z0-9]*_[A-Z0-9_]*[,;)]?$",
	// A field or a property path: process.env.DB_PASSWORD, cfg?.pass, also
	// inside an escaped JSON string.
	"^[A-Za-z_$][\\w$]*(?:\\??\\.[A-Za-z_$][\\w$]*)+(?:[,;)]|\\\\[nrt])*$",
	// A camelCase or PascalCase variable that names another password:
	// proxyPassword, DefaultKeyStorePass. A plain word such as redispass can
	// be the password.
	"^[a-z][a-z0-9]*(?:[A-Z][a-z0-9]*)*(?:Pass|Password|Passwd|Pwd)[,;)]?$|^(?:[A-Z][a-z0-9]+)+(?:Pass|Password|Passwd|Pwd)[,;)]?$",
	"^(?:String|string|str|&str|Option<.*|SecretString|bool|int)[,;>)]?$",
	// The stock fake passwords of tests and docs, as they are: a password
	// that starts with one can be real.
	"(?i)^(?:hunter2|s3cr3t)[,;)]?$",
}

// exampleHost matches a URL whose host is a domain reserved for examples
// (RFC 2606, RFC 6761): example.com, example.org, example.net, and the .test,
// .example, and .invalid names. A credential there is a fixture. It runs on
// the whole match, which ends with the host.
var exampleHost = "(?i)@(?:[a-z0-9_-]+\\.)*(?:example\\.(?:com|org|net)|example|[a-z0-9_-]+\\.(?:example|test|invalid))$"

// gkRules are the rules gk adds to the gitleaks ruleset, which rules.json
// keeps as gitleaks ships it. A service password is often short or low in
// entropy, so generic-api-key does not report it.
var gkRules = []jsonRule{{
	ID:          "gk-service-password",
	Regex:       "(?i)\\b(?:[a-z0-9]{1,24}[_.-]){0,3}(?:db\\d{0,2}|database|datasource|postgres(?:ql)?|mysql|mariadb|mongo(?:db)?|oracle|mssql|sqlserver|jdbc|cassandra|neo4j|clickhouse|influx(?:db)?|elastic(?:search)?|es|rabbitmq|amqp|mq|kafka|sasl|redis|ldap|smtp|e?mail|imap|s?ftp|keycloak|jenkins|nexus|sonar(?:qube)?|grafana|proxy|key-?store|trust-?store|admin|root)[_.-]?(?:[a-z0-9]{1,24}[_.-]){0,2}(?:pass(?:word|wd)?|pwd)[\"']?[ \\t]{0,8}[=:][ \\t]{0,8}[\"']?([^\\s\"'`$<>{}()\\[\\];,%#][^\\s\"'`<>{}()\\[\\];,]{5,63})(?:[\"'`\\s;,]|$)",
	Keywords:    []string{"pass", "pwd"},
	SecretGroup: 1,
	Allowlists:  []jsonRuleAllow{{Regexes: placeholderValues}},
}, {
	// scheme://user:password@host, as in a database, broker, or Git URL.
	ID:          "gk-url-credential",
	Regex:       "(?i)\\b[a-z][a-z0-9+.-]{1,20}://[^\\s:/?#@'\"`<>]{0,64}:([^\\s:/?#@'\"`<>]{6,128})@[a-z0-9_.-]{1,253}",
	Keywords:    []string{"://"},
	SecretGroup: 1,
	Allowlists: []jsonRuleAllow{
		{Regexes: placeholderValues},
		{RegexTarget: "match", Regexes: []string{exampleHost}},
	},
}, {
	// Password=…; in an ADO.NET or ODBC connection string, and password=… in
	// the query of a JDBC URL.
	ID:          "gk-connection-string-password",
	Regex:       "(?i)[;?&][ \\t]?(?:password|pwd)=([^;&\\s\"'`]{4,128})",
	Keywords:    []string{"password=", "pwd="},
	SecretGroup: 1,
	Allowlists:  []jsonRuleAllow{{Regexes: placeholderValues}},
}, {
	// A password given on a command line or in a client file: sshpass -p,
	// --password, PGPASSWORD and MYSQL_PWD, mysql -p, a .netrc entry, and a
	// JAAS login module.
	ID: "gk-cli-password",
	Regex: "\\bsshpass[ \\t]{1,8}-p[ \\t]{0,8}['\"]?([^\\s'\"`]{4,128})" +
		// A value of only lowercase letters after --password is prose in
		// help text: "--password takes precedence".
		"|(?i:--password[= ]['\"]?((?-i:[a-z]{0,64}[^a-z\\s'\"`\\])\\[(<{$-][^\\s'\"`\\])]{0,126})))" +
		"|(?i:\\b(?:PGPASSWORD|MYSQL_PWD)=['\"]?([^\\s'\"`]{4,128}))" +
		"|\\bmysql(?:dump|admin|import)?[ \\t](?:[^\\n|;&]{0,200}?[ \\t])?-p([^\\s'\"`-][^\\s'\"`]{3,127})" +
		"|(?i:\\bmachine[ \\t]{1,8}\\S{1,253}[ \\t]{1,8}login[ \\t]{1,8}\\S{1,128}[ \\t]{1,8}password[ \\t]{1,8}(\\S{4,128}))" +
		"|(?i:loginmodule\\b[^;\\n]{0,200}?\\bpassword[ \\t]{0,8}=[ \\t]{0,8}\"([^\"\\s]{4,128})\")",
	Keywords: []string{"sshpass", "--password", "pgpassword", "mysql_pwd", "mysql", "machine", "loginmodule"},
	Allowlists: []jsonRuleAllow{
		{Regexes: placeholderValues},
		// Shorter than any password, or a shell escape: --password \"$(cat f)\".
		{Regexes: []string{"^.{0,3}$", "^\\\\"}},
	},
}, {
	// A key named only password, pass, passwd, or pwd in a configuration
	// file. The name says generic so that a more specific rule on the same
	// line, such as gk-service-password on a YAML key path, wins.
	ID:          "gk-generic-password",
	Regex:       "(?i)(?:^|[\\s\"'{,])[\"']?(?:password|passwd|pwd)[\"']?[ \\t]{0,8}[=:][ \\t]{0,8}[\"']?([^\\s\"'`$<>{}()\\[\\];,%#][^\\s\"'`<>{}()\\[\\];,]{5,63})(?:[\"'`\\s;,]|$)",
	Path:        "(?i)(?:\\.(?:env|properties|ya?ml|ini|conf|cfg|cnf|toml|json|xml|config|tfvars)|(?:^|/)\\.env[^/]*)$",
	Keywords:    []string{"pass", "pwd"},
	SecretGroup: 1,
	Allowlists: []jsonRuleAllow{
		{Regexes: placeholderValues},
		// The word "password" translated for a login form.
		{Paths: []string{"(?i)(?:^|/)(?:locales?|i18n|l10n|lang|langs|translations?|messages)/"}},
	},
}}
