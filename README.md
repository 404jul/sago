<p align="center">
  <img src="assets/logo.png" width="140" alt="sago logo">
</p>

<h1 align="center">sago</h1>

<p align="center">
  <strong>A SAS interpreter in Go.</strong><br>
  Run <code>.sas</code> programs and get a single self-contained HTML report with
  tables, charts, and a SAS-style log.
</p>

<p align="center">
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-blue.svg"></a>
  <img alt="Go 1.23+" src="https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white">
  <img alt="Tested against scipy, statsmodels, R and SAS" src="https://img.shields.io/badge/tested%20against-scipy%20%C2%B7%20statsmodels%20%C2%B7%20R%20%C2%B7%20SAS-8A2BE2">
</p>

## Quick start

```
go build -o sago ./cmd/sago
./sago program.sas                 # writes program.html next to it
./sago -o report.html program.sas  # explicit output ('-' = stdout)
./sago -q program.sas              # do not echo the log to stderr
./sago -allow-http program.sas     # allow PROC HTTP (trusted programs only)
```

Save this as `hello.sas` and run `./sago hello.sas`:

```sas
data class;
  set sashelp.class;
  bmi = 703 * weight / (height * height);
run;

proc means data=class n mean std min max;
  var height weight bmi;
run;

proc sgplot data=class;
  scatter x=height y=weight / group=sex;
run;
```

The report contains the MEANS table, an SVG scatter plot, and the log.

- **Bundled data:** `SASHELP.CLASS`, `SASHELP.CARS`, `SASHELP.IRIS`, `SASHELP.HEART`.
- **File paths:** relative paths resolve against the program's directory. An
  absolute path that does not exist falls back to a file with the same base name
  in that directory.

## Implemented methods

Statements, options, and per-procedure limits are in the
[language and procedure reference](docs/reference.md).

| Area | Methods | Procedures |
|---|---|---|
| Descriptive statistics | moments, quantiles, confidence limits, normality tests, tests for location | `MEANS`, `SUMMARY`, `UNIVARIATE` |
| t tests | one-sample, two-sample (pooled and Satterthwaite), paired, TOST equivalence | `TTEST` |
| Categorical data | chi-square, Fisher's exact (2×2), McNemar, Bowker, kappa, Cochran-Mantel-Haenszel, Cochran-Armitage trend, binomial proportion | `FREQ` |
| Correlation | Pearson, Spearman, Kendall tau-b, partial | `CORR` |
| Linear regression | OLS and weighted, model selection, lack of fit, collinearity, influence diagnostics | `REG` |
| ANOVA and linear models | one-way and factorial, ANCOVA, Type I/III tests, contrasts, LS-means, multiple comparisons, Welch, homogeneity of variance | `GLM`, `ANOVA` |
| Generalized linear models | binary logistic regression, Poisson regression with offset | `LOGISTIC`, `GENMOD` |
| Nonlinear regression | nonlinear OLS, White and Breusch-Pagan tests | `MODEL` |
| Nonparametric tests | Wilcoxon, Kruskal-Wallis, median, Van der Waerden, Savage, Kolmogorov-Smirnov, Cramér-von Mises, Kuiper, scale tests, Hodges-Lehmann, Fligner-Policello, DSCF | `NPAR1WAY` |
| Survival analysis | Kaplan-Meier, log-rank and Wilcoxon tests, Cox proportional hazards | `LIFETEST`, `PHREG` |
| Sampling and transforms | simple random, with-replacement, and systematic sampling; ranking; standardization | `SURVEYSELECT`, `RANK`, `STANDARD` |
| Data management | print, sort, import/export, metadata, SQL queries | `PRINT`, `SORT`, `IMPORT`, `EXPORT`, `CONTENTS`, `DATASETS`, `SQL` |
| Graphics | scatter, series, regression, loess, histogram, density, box, bar, panels, scatter matrices | `SGPLOT`, `SGPANEL`, `SGSCATTER`, `PLOT`, `GPLOT` |

The DATA step, the macro language (`%MACRO`, `%IF`, `%DO`, `%EVAL`, `%SYSFUNC`),
`PROC HTTP`, `.xlsx` import and export, and ODS table selection and output are
also supported. See the [reference](docs/reference.md) for details.

**`PROC HTTP` is off by default.** A SAS program can contact internal services
and send local files to a remote host, so `-allow-http` is only for programs you
trust. Requests time out after 30 seconds.

## Limitations

- **Not implemented:** hash objects, the `MODIFY` statement, permanent SAS
  libraries, and any procedure not listed above (for example `TRANSPOSE`,
  `FORMAT`, `TABULATE`, `MIXED`, `NLIN`). An unlisted procedure logs an error.
  The macro language covers the common statements and functions in the
  [reference](docs/reference.md#macro-language), not all of SAS macro.
- **Ignored options:** some unsupported statements and options are skipped
  without a warning. Check the [reference](docs/reference.md) before relying on
  an option it does not list.
- **Random numbers:** `RANUNI` reproduces the SAS stream. `RAND` and
  `SURVEYSELECT` are repeatable for a given seed but do not match SAS draws.

## Testing

```
go test ./internal/sas
```

Unit tests compare results with scipy, statsmodels, R, and published SAS/STAT
output. The conformance test in [`sascheck/`](sascheck/README.md) compares sago
with output captured from real SAS. It currently fails for some procedures;
open differences are listed in [`sascheck/BUGS.md`](sascheck/BUGS.md).

## Layout

```
cmd/sago          command-line interface
internal/sas      interpreter: lexer, DATA step, procedures, statistics, HTML/SVG output
docs/             language and procedure reference
sascheck/         conformance tests against real SAS
```

## License

[MIT](LICENSE)
