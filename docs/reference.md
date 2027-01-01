# Language and procedure reference

What sago implements, and where it differs from SAS. If an option is not listed,
assume it is unsupported. Many unlisted options are skipped without a warning.

- [Statistical procedures](#statistical-procedures)
- [Data and utility procedures](#data-and-utility-procedures)
- [Graphics](#graphics)
- [PROC SQL](#proc-sql)
- [DATA step](#data-step)
- [Global statements](#global-statements)
- [Macro language](#macro-language)

`BY` is supported by `CORR`, `FREQ`, `GLM`, `ANOVA`, `LOGISTIC`, `MEANS`,
`SUMMARY`, `MODEL`, `NPAR1WAY`, `PRINT`, `REG`, `STANDARD`, `TTEST`,
`UNIVARIATE`, and the `SG` procedures. `GENMOD`, `PHREG`, `LIFETEST`, `RANK`, and
`SURVEYSELECT` ignore it and process the whole data set.

## Statistical procedures

### MEANS, SUMMARY

- **Statistics:** `N`, `NMISS`, `MEAN`, `STD`, `VAR`, `STDERR`, `CV`, `MIN`, `MAX`,
  `RANGE`, `SUM`, `SUMWGT`, `USS`, `CSS`, `SKEWNESS`, `KURTOSIS`, `MEDIAN`, `MODE`,
  percentiles, `Q1`, `Q3`, `QRANGE`, `T`, `PROBT`, `CLM`, `LCLM`, `UCLM`
- **Statements:** `VAR`, `CLASS`, `TYPES`, `WAYS`, `WEIGHT`, `FREQ`, `ID`, `OUTPUT OUT=`
- **Options:** `ALPHA=`, `MAXDEC=`, `VARDEF=`, `NWAY`, `MISSING`, `NOPRINT`, `AUTONAME`,
  `AUTOLABEL`, `NOINHERIT`

### UNIVARIATE

- **Output:** moments, basic measures, quantiles, extreme observations, tests for
  location (Student's t, sign, signed rank), normality tests, confidence limits (`CIBASIC`)
- **Statements:** `VAR`, `CLASS`, `OUTPUT OUT=` (including `PCTLPTS=`, `PCTLPRE=`),
  `HISTOGRAM` (normal and kernel curves), `QQPLOT`, `PROBPLOT`
- **Options:** `NORMAL`, `MU0=`, `ALPHA=`, `PCTLDEF=`, `PLOT`, `NOPRINT`
- **Limits:** other fitted distributions, `CDFPLOT`, and `PPPLOT` are ignored

### TTEST

- **Designs:** one-sample; two-sample with pooled and Satterthwaite tests and the
  equality-of-variances test; paired (`PAIRED a*b`)
- **Options:** `H0=`, `ALPHA=`, `SIDES=2|L|U`, `TOST()` for the two-sample design, `PLOTS=NONE`
- **Limits:** `WEIGHT` and `FREQ` statements are ignored

### FREQ

- **Tables:** one-way, two-way, and three-way (stratified); `WEIGHT` statement
- **`CHISQ`:** Pearson, likelihood-ratio, continuity-adjusted, and Mantel-Haenszel
  chi-square, with Fisher's exact test for 2×2 tables; goodness of fit with
  `TESTP=` or `TESTF=`
- **`AGREE`:** McNemar, Bowker, and kappa
- **`CMH`:** Cochran-Mantel-Haenszel statistics and common odds ratios for 2×2 strata
- **`TREND`:** Cochran-Armitage test
- **`BINOMIAL`:** Wald and exact confidence limits and tests
- **`EXACT` statement:** `BINOMIAL`, `MCNEMAR`, `AGREE`
- **Display and output:** `EXPECTED`, `DEVIATION`, `CELLCHI2`, `NOROW`, `NOCOL`,
  `NOPERCENT`, `NOCUM`, `MISSING`, `NOPRINT`, `OUT=`, `OUTPCT`, `OUTEXPECT`
- **Limits:** `RELRISK`, `MEASURES`, and the `OUTPUT` statement are ignored. Tables
  with more than three variables are not displayed correctly.

### CORR

- **Measures:** Pearson, Spearman, Kendall tau-b; partial correlation with `PARTIAL`
- **Statements:** `VAR`, `WITH`, `PARTIAL`
- **Options:** `COV`, `CSSCP`, `NOMISS`, `NOPROB`, `NOSIMPLE`, `NOCORR`, `OUTP=`, `OUTS=`, `OUTK=`
- **Limits:** `HOEFFDING` and `ALPHA` log a warning and are ignored

### REG

- **Statements:** one or more `MODEL` statements, `TEST`, `WEIGHT`, `ID`, `OUTPUT OUT=`
- **Model options:** `NOINT`, `ALPHA=`, `CLB`, `CLM`, `CLI`, `P`, `R`, `INFLUENCE`,
  `LACKFIT`, `SS1`, `SS2`, `STB`, `TOL`, `VIF`, `COLLIN`, `COLLINOINT`
- **Selection:** `SELECTION=FORWARD|BACKWARD|STEPWISE` with `SLENTRY=` and `SLSTAY=`
- **`OUTPUT` statistics:** predicted values, residuals, `STUDENT`, `RSTUDENT`, `COOKD`,
  `H`, `DFFITS`, `PRESS`, `STDP`, `STDR`, `STDI`, `LCL`, `UCL`, `LCLM`, `UCLM`
- **Plots:** diagnostics panel, residual plots, fit plot
- **Limits:** other selection methods log a warning and fit the full model; `RESTRICT`
  is ignored

### GLM, ANOVA

- **Models:** any mix of `CLASS` and continuous effects, with crossed and nested terms;
  Type I and Type III tests; `WEIGHT` and `OUTPUT OUT=`
- **Model options:** `NOINT`, `SOLUTION`, `CLPARM`, `ALPHA=`
- **`CONTRAST`, `ESTIMATE`:** user-specified linear functions
- **`LSMEANS`:** least-squares means, with `STDERR`
- **`MEANS`:** `TUKEY`, `BON`, `SIDAK`, `SCHEFFE`, `LSD`/`T`, `DUNNETT`, shown as `CLDIFF` or
  `LINES`
- **One-way models:** `WELCH`, `HOVTEST=` (Levene, Brown-Forsythe, Bartlett)
- **Limits:** `RANDOM`, `REPEATED`, `DUNCAN`, `SNK`, `WALLER`, and `LSMEANS` comparisons
  (`PDIFF`, `ADJUST=`) are ignored

### LOGISTIC

- **Models:** binary logit fitted by Newton-Raphson; continuous and `CLASS` effects
  (`PARAM=EFFECT|REF`, `REF=`); `FREQ` statement; `DESCENDING`
- **Output:** fit statistics; likelihood-ratio, score, and Wald tests; estimates; odds
  ratios with confidence limits; association statistics, including `c` and Somers' D
- **Limits:** the response must have two levels. `MODEL y(EVENT='1')` is an error; use
  `DESCENDING`. Write interactions as `a|b`, because `a*b` is an error. `MODEL` options
  after `/` (such as `SELECTION=` and `LACKFIT`) and the `OUTPUT` statement are ignored.

### GENMOD

- **Models:** Poisson regression with a log link; `OFFSET=`
- **Output:** goodness-of-fit criteria and parameter estimates
- **Limits:** other distributions and links are an error. `CLASS` is ignored, so code
  categorical predictors as numeric indicators.

### MODEL

- **Models:** nonlinear ordinary least squares, from programming statements, `PARMS`, and `FIT`
- **`FIT` options:** `WHITE` and `BREUSCH=` heteroscedasticity tests

### NPAR1WAY

| Purpose | Options |
|---|---|
| Location | `WILCOXON` (with Kruskal-Wallis), `MEDIAN`, `VW`, `SAVAGE`, `ANOVA` |
| Scale | `MOOD`, `KLOTZ`, `AB`, `ST`, `CONOVER` |
| Distribution | `EDF` or `KS` (Kolmogorov-Smirnov, Cramér-von Mises, Kuiper), `D` |
| Estimation and comparison | `HL` (Hodges-Lehmann), `FP` (Fligner-Policello), `DSCF` |

- **`EXACT` statement:** `WILCOXON` and `HL`
- **Limits:** `PERM`, exact tests for other scores, and the `OUTPUT` statement are ignored

### LIFETEST

- **Methods:** Kaplan-Meier estimates with Greenwood standard errors, survival-time
  quantiles, and mean
- **Tests across strata:** log-rank, Wilcoxon, −2 log(LR)
- **Statements:** `TIME t*status(values)`, `STRATA` with one variable; `ALPHA=`
- **Limits:** additional `STRATA` variables and `METHOD=LT` are ignored

### PHREG

- **Models:** Cox proportional hazards with numeric covariates, `MODEL t*status(values)=...`
- **Ties:** `TIES=BRESLOW|EFRON`, specified on the `PROC PHREG` statement. SAS puts it on
  the `MODEL` statement, which is an error in sago.
- **Limits:** `CLASS`, `STRATA`, and `HAZARDRATIO` are ignored

### SURVEYSELECT, RANK, STANDARD

| Procedure | Supported | Limits |
|---|---|---|
| `SURVEYSELECT` | `METHOD=SRS\|URS\|SYS`, `SAMPSIZE=`, `SAMPRATE=`, `REPS=`, `SEED=`, `OUTHITS`, `OUT=` | `STRATA` is ignored |
| `RANK` | `GROUPS=`, `TIES=MEAN\|LOW\|HIGH`, `DESCENDING`, `PERCENT`, `OUT=` | ranks replace the original values; naming new variables with `RANKS` is an error; `PERCENT` returns fractions from 0 to 1 |
| `STANDARD` | `MEAN=`, `STD=`, `VAR`, `OUT=` | |

## Data and utility procedures

| Procedure | Supported |
|---|---|
| `PRINT` | `VAR`, `ID`, `BY`, `SUM`, `WHERE`, `NOOBS`, `LABEL`, `SPLIT=`, data set options `OBS=` and `FIRSTOBS=` |
| `SORT` | `BY` with `DESCENDING`, `OUT=`, `NODUPKEY`, `NODUPRECS`, `DUPOUT=` |
| `IMPORT` | `DBMS=CSV\|TAB\|DLM\|XLSX`, `DELIMITER=`, `GETNAMES=`, `DATAROW=`, `GUESSINGROWS=`; for XLSX, `SHEET=`, `RANGE=` (see below) |
| `EXPORT` | `DBMS=CSV\|TAB\|DLM\|XLSX`, `DELIMITER=`, `PUTNAMES=`; for XLSX, `SHEET=` (`RANGE=` is not supported) |
| `HTTP` | `URL=`, `METHOD=`, `IN=`, `OUT=`, `CT=`, `HEADEROUT=`, `HEADERS` statement; requires `-allow-http` (see below) |
| `CONTENTS` | variable list, `VARNUM`, `SHORT` |
| `DATASETS` | `DELETE`, `KILL` |

### XLSX import and export

- `DBMS=XLSX` reads and writes `.xlsx` workbooks. `IMPORT` and `EXPORT` both reject any `DBMS=` value other than `CSV`, `TAB`, `DLM`, or `XLSX`. When `DBMS=` is omitted, an `.xlsx` file name selects `XLSX`.
- **Import:** `SHEET=` picks a worksheet (default: the first). `RANGE=` (import only) limits the cells read, for example `RANGE="Sheet1$B2:D6"`; the sheet name before `$` is optional (`"B2:D6"`). `GETNAMES=YES` (default) takes the first row of the sheet or range as variable names. `GETNAMES=NO` keeps that row as data and, for Excel only, names the variables `A`, `B`, `C`, ... (delimited files use `VAR1`, `VAR2`, ...). Invalid names are made valid and duplicates are made unique.
- **Types:** a column whose cells are all numbers is numeric; any text makes it character. Date cells become SAS day counts (format `DATE9.`). Datetime and time cells become seconds (formats `DATETIME20.` and `TIME8.`). A column mixing dates and datetimes is a datetime column. A column mixing dates or times with plain numbers is numeric.
- **Missing values:** empty cells are missing. A row that the file stores explicitly but leaves empty, as `EXPORT` does for an all-missing observation, is read back as an all-missing observation. Rows the file omits entirely are skipped.
- **Export:** writes one worksheet, `Sheet1` unless `SHEET=` is given. `RANGE=` is an error. `PUTNAMES=YES` (default) writes a header row. Numbers, character values, and values with a SAS date, datetime, or time format are written as typed cells; dates and datetimes must fall between 1900-01-01 and 9999-12-31, otherwise the export fails. Missing values are left empty.
- Export always writes a new single-sheet workbook. Without `REPLACE` an existing file is an error; with `REPLACE` the whole file is replaced, including any other sheets.

### HTTP

`PROC HTTP` makes a network request. It is **disabled by default**: without
`-allow-http` on the command line, it logs an error that names the flag. Enable
the flag only for programs you trust, since a SAS program can reach internal
services and send local files (via `IN=`) to a remote host.

- `URL=` is required. `METHOD=` defaults to `GET`. `IN=` is a fileref or a quoted string literal sent as the request body, `CT=` sets its content type, and `OUT=` is a fileref that receives the response body.
- A request times out after 30 seconds, covering the whole request including reading the response. The timeout is fixed and cannot be changed.
- `HEADEROUT=` is a fileref that receives the response headers. The `HEADERS "Name"="value";` statement adds request headers.
- After each request the global macro variables `SYS_PROCHTTP_STATUS_CODE` and `SYS_PROCHTTP_STATUS_PHRASE` hold the response status, including non-2xx statuses.
- The `PROC HTTP` step's source (URL, headers, body) is not shown in the HTML report, and logged URLs show only scheme, host, and path.

## Graphics

Charts are embedded in the report as SVG.

| Procedure | Supported |
|---|---|
| `SGPLOT` | `SCATTER`, `SERIES`, `STEP`, `NEEDLE`, `REG`, `LOESS`, `HISTOGRAM`, `DENSITY`, `VBOX`, `HBOX`, `VBAR`, `HBAR`, `VLINE`, `HLINE`, `DOT`, `BAND` (with `X=`), `REFLINE`, `LINEPARM`, `INSET`, `KEYLEGEND`, axis statements, `GROUP=` |
| `SGPANEL` | `PANELBY` with `ROWS=` and `COLUMNS=`, and the plot statements above |
| `SGSCATTER` | `PLOT`, `COMPARE`, `MATRIX` |
| `PLOT`, `GPLOT` | scatter plots |

`PBSPLINE` logs a warning, and the plot is drawn without the spline.

## PROC SQL

- **Queries:** `SELECT` with `WHERE`, `GROUP BY`, `HAVING`, `ORDER BY`, `DISTINCT`, `CASE`,
  `CALCULATED`, subqueries, and `EXISTS`; summary functions with remerging
- **Joins:** inner, left, right, full, cross
- **Set operators:** `UNION`, `OUTER UNION`, `EXCEPT`, `INTERSECT`, with `CORR`
- **Tables:** `CREATE TABLE ... AS`, `CREATE TABLE ... LIKE`, `DROP TABLE`
- **Column attributes:** `FORMAT=`, `LABEL=`
- **Not supported (error):** `SELECT INTO`, `CREATE VIEW`, `INSERT`, `UPDATE`, `DELETE`, `ALTER`

## DATA step

- **Reading data:** `SET` (including `BY`, `END=`, `IN=`, `NOBS=`, `POINT=`), `MERGE`,
  `UPDATE`, `INFILE`, `INPUT` (list, column, and formatted), `DATALINES`
- **`INFILE` options:** `DLM=`/`DELIMITER=`, `DSD` (defaults to a comma), `MISSOVER`,
  `TRUNCOVER`, `STOPOVER`, `FIRSTOBS=`, `OBS=`, `END=`, `COLUMN=`/`COL=`, and
  `ENCODING=` (`UTF-8`, `ASCII`, or `ANY`). Unsupported options log an error.
- **`INPUT`:** `:informat` reads a delimited field; an informat without `:` reads
  a fixed width. `@` and `@@` hold the current record. `_INFILE_` is read-only.
- **Control flow:** `IF/THEN/ELSE`, subsetting `IF`, `WHERE`, iterative `DO`, `DO WHILE`,
  `DO UNTIL`, `SELECT/WHEN`, `OUTPUT`, `DELETE`, `STOP`, `RETURN`, `LEAVE`, `CONTINUE`
- **Variables:** arrays, `RETAIN`, sum statement, `KEEP`, `DROP`, `RENAME`, `LENGTH`, `LABEL`,
  `FORMAT`, `INFORMAT`, `ATTRIB`, `FIRST.` and `LAST.`
- **Output:** `PUT`
- **Not supported (error):** `MODIFY`, hash objects, pointer-variable `INPUT`

### Functions

| Group | Functions |
|---|---|
| Mathematical | `ABS` `CEIL` `CEILZ` `COMB` `DIGAMMA` `EXP` `FACT` `FLOOR` `FLOORZ` `GAMMA` `INT` `INTZ` `LGAMMA` `LOG` `LOG10` `LOG1PX` `LOG2` `MOD` `PERM` `ROUND` `SIGN` `SQRT` |
| Trigonometric | `ARCOS` `ARSIN` `ATAN` `ATANH` `COS` `COSH` `SIN` `SINH` `TAN` `TANH` |
| Statistical | `CSS` `CV` `KURTOSIS` `MAX` `MEAN` `MEDIAN` `MIN` `N` `NMISS` `PCTL` `RANGE` `SKEWNESS` `STD` `STDERR` `SUM` `USS` `VAR` |
| Probability | `BETAINV` `CDF` `CINV` `FINV` `LOGPDF` `PDF` `POISSON` `PROBBNML` `PROBCHI` `PROBF` `PROBIT` `PROBNORM` `PROBT` `QTUKEY` `QUANTILE` `SDF` `TINV` |
| Character | `BYTE` `CAT` `CATS` `CATT` `CATX` `COMPRESS` `COUNT` `COUNTW` `FIND` `INDEX` `INDEXC` `KLOWCASE` `LEFT` `LENGTH` `LENGTHC` `LENGTHN` `LOWCASE` `PROPCASE` `RANK` `REPEAT` `REVERSE` `RIGHT` `SCAN` `STRIP` `SUBSTR` `SUBSTRN` `TRANSLATE` `TRANSTRN` `TRANWRD` `TRIM` `TRIMN` `UPCASE` |
| Files and directories | `DCREATE` `FILEEXIST` |
| Date and time | `DATE` `DATEPART` `DAY` `DHMS` `HMS` `INTCK` `INTNX` `MDY` `MONTH` `QTR` `TIMEPART` `TODAY` `WEEKDAY` `YEAR` |
| Other | `CMISS` `COALESCE` `COALESCEC` `DIF` `DIM` `HBOUND` `IFC` `IFN` `INPUT` `INPUTC` `INPUTN` `LAG` `LBOUND` `MISSING` `PUT` `PUTC` `PUTN` `SYMGET` |
| Random numbers | `RAND` `RANBIN` `RANEXP` `RANGAM` `RANNOR` `RANPOI` `RANTBL` `RANUNI` |

`CDF`, `PDF`, `SDF`, and `QUANTILE` accept the normal, t, chi-square, F, uniform,
exponential, gamma, beta, lognormal, binomial, Poisson, Bernoulli, and geometric
distributions. `RAND` uses the Mersenne Twister and does not reproduce SAS draws.

## Global statements

- **Macro variables:** `%LET`, `&name`, `%PUT`, `CALL SYMPUT`, `CALL SYMPUTX`; see [Macro language](#macro-language).
- **Titles and options:** `TITLE`, `FOOTNOTE`, `OPTIONS`
- **Files:** `FILENAME` assigns a fileref to a file. `FILENAME ... ZIP` is not
  supported. `LIBNAME` is accepted, but data sets last only for the current run;
  nothing is read from or written to the library path.
- **ODS:** `SELECT`, `EXCLUDE`, `OUTPUT` (tables become data sets), `GRAPHICS`,
  `PROCTITLE`. Results always go to the HTML report; other destinations are ignored.

## Macro language

- **Definitions:** `%MACRO name(params); ... %MEND;` with positional and keyword parameters (`name=default`). Call with `%name(1, key=2)`; calls may be nested and appear inside other macros. Arguments are split at top-level commas, and empty positional arguments are allowed.
- **Logic:** `%IF ... %THEN ... %ELSE`, `%DO ... %END`, iterative `%DO i=1 %TO n %BY k`, `%DO %WHILE`, `%DO %UNTIL`. Conditions are evaluated like `%EVAL` (integer arithmetic, comparison, `AND`/`OR`/`NOT`). They work in open code as well as inside macros, and a false `%IF` skips its statements.
- **Scopes:** `%GLOBAL` and `%LOCAL` declare variables. Each macro call has a local table that holds its parameters. Reads search the innermost scope outward to the global table. `%LET` updates the nearest existing variable, otherwise it creates one in the current scope (global in open code).
- **Functions:** `%EVAL` (integer), `%SYSEVALF` (floating point), `%SYSFUNC` (DATA step functions), and the quoting functions `%STR`, `%NRSTR`, `%QUOTE`.
- **Execution order:** each complete step runs before later source is expanded. Values set by `CALL SYMPUT`, `CALL SYMPUTX` or `PROC HTTP` can be used by later `&name` references and `%IF` conditions, including inside macros.
- Other macro statements and functions are not implemented; logic is not a full SAS macro processor.
