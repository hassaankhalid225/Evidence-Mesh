package templates

// Quotations and sources used by the templates. Every clause number and every quotation here is
// taken from docs/research/01-standards-validation.md (verified against the primary documents,
// all accessed 2026-12-15). Do not add a clause or a quotation that is not in that file.

// Source is one cited document.
type Source struct {
	Key      string
	Title    string
	URL      string
	Accessed string
}

// Cited documents (research IDs S2, S6, S8).
var (
	SrcCode = Source{"FSR Code", "Forensic Science Regulator, Code of Practice, Version 2 (May 2025; in force 2 October 2025)",
		"https://assets.publishing.service.gov.uk/media/68401f4be550203c8209cce9/2025_05_20_Code_of_Practice_final.pdf", "2026-12-15"}
	SrcG218 = Source{"FSR-G-218", "Forensic Science Regulator, Method Validation in Digital Forensics, FSR-G-218 Issue 2",
		"https://assets.publishing.service.gov.uk/media/5f6ca608d3bf7f7231ac65e0/218_Method_Validation_in_Digital_Forensics_Issue_2_New_Base_Final.pdf", "2026-12-15"}
	SrcISO = Source{"ISO/IEC 17025", "ISO/IEC 17025:2017, General requirements for the competence of testing and calibration laboratories (public copy incorporated by reference)",
		"https://law.resource.org/pub/us/cfr/ibr/inc/iec/iec.17025.2017.pdf", "2026-12-15"}
)

func code(clause string) string { return "FSR Code of Practice v2, " + clause }
func g218(par string) string    { return "FSR-G-218 Issue 2, §" + par }
func iso(clause string) string  { return "ISO/IEC 17025:2017, " + clause }

// ThirdPartyQuote is shown under the notice of every template.
var ThirdPartyQuote = Quote{"A statement from a third party that the method is valid is not an acceptable alternative", g218("8.2.1")}

// Verbatim quotations (docs/research/01-standards-validation.md, §1.2, §1.3, §1.6 and §2).
var (
	q2432    = Quote{"shall review the data to determine the adequacy, reliability and relevance to the intended use and the end user requirements", code("24.3.2")}
	q2481    = Quote{"shall be established in advance of the experimental part of the validation study or the review of validation data", code("24.8.1 (acceptance criteria)")}
	q2495    = Quote{"independence from the development of the method", code("24.9.5 (sign-off of the validation plan)")}
	q24918   = Quote{"may not always require a full revalidation exercise. However, the impact of the change shall be risk assessed, verified against the original validation and authorised", code("24.9.18 (minor changes)")}
	q24919   = Quote{"A revalidation exercise shall be carried out when changes are assessed to have the potential to influence the results obtained.", code("24.9.19")}
	q24101   = Quote{"shall be retained for 30 years after the last use of the method", code("24.10.1 (the validation/verification report summary)")}
	q24111   = Quote{"by personnel not involved in the development of the method or conducting the validation process", code("24.11.1 (independent evaluation)")}
	q24131   = Quote{"no more than two sides of A4 paper in plain language", code("24.13.1 (statement of validation/verification completion)")}
	q24131b  = Quote{"strengths, weaknesses, and limitations", code("24.13.1")}
	q97410   = Quote{"Methods are validated to a specific configuration; any changes in any of the constituent parts (hardware, firmware, script, operating system etc.) may affect its overall operation and any dependent systems, and could invalidate the validation.", code("97.4.10")}
	q97411   = Quote{"Any proposed change shall be risk assessed at the method level as even a patch in a software tool may adversely affect the operation of a second tool or process using its output, e.g. giving a plausible but incorrect date stamp.", code("97.4.11")}
	qG218613 = Quote{"An update to a method (for example, new equipment, software version)… will require a risk assessment, targeting and usually testing the specific changes. If the risk assessment or testing determines that the change is significant then it may need full re-validation.", g218("6.1.3(c)")}
	qG218811 = Quote{"fully approved, partially accepted or not recommended for use", g218("8.1.1")}
	qISO7222 = Quote{"When changes are made to a validated method, the influence of such changes shall be determined and where they are found to affect the original validation, a new method validation shall be performed.", iso("7.2.2.2")}
	qISO7224 = Quote{"e) a statement on the validity of the method, detailing its fitness for the intended use", iso("7.2.2.4 (validation records)")}
)
