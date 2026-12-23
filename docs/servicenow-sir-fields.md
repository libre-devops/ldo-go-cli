# Security incident fields

[Back to ServiceNow](servicenow.md)

Every field of a ServiceNow security incident (`sn_si_incident`), as a developer instance
on the Australia release with Security Incident Response 14.4.4 defines it. Another
instance can add fields, choices and rules of its own: `ldo-go snow sir fields` and
`ldo-go snow sir choices` read them from yours.

A security incident extends `sm_order`, which extends `task`, so most of its fields come
from those two. `raise` sets any field marked settable with `--set FIELD=VALUE`: a choice by
its value or label, a reference by its sys_id or the name it is shown by, a list with
commas between.

```bash
ldo-go snow sir raise "Phishing email reported by finance" -d "Three people clicked" -s category=Phishing -s "subcategory=Spear phishing" -s severity=High -s "assignment_group=Security Incident Assignment"
```

## The fields you will use

| Field | Label | Takes | What it is |
| --- | --- | --- | --- |
| `short_description` | Short description | string | What happened, in a line. The first argument to `raise`, and what it matches an open security incident by, so a second run raises nothing. |
| `description` | Description | string | The full account: what was seen, where, and what has been done. `-d` on `raise`. |
| `category` | Category | string, a choice | What kind of incident it is (see the choices below). |
| `subcategory` | Subcategory | string, a choice | The kind within the category. Its values repeat across categories, so `raise` needs the category with it. |
| `severity` | Severity | integer, a choice | How bad the threat is, technically: 1 High, 2 Medium (the default), 3 Low. |
| `business_criticality` | Business impact | integer, a choice | Business impact: 1 Critical, 2 High, 3 Non-critical (the default). |
| `priority` | Priority | integer, a choice | 1 Critical to 5 Planning. Not worked out from severity on the instance this was read from: a security incident raised with severity High kept the default, 4 - Low. Set it yourself. |
| `risk` | Risk | integer, a choice | The risk as a person judges it: Very High, High, Moderate (the default), Low, None. |
| `state` | State | integer, a choice | Where it stands: Draft, Analysis, Contain, Eradicate, Recover, Review, Closed or Cancelled. A new one starts in Draft. |
| `assignment_group` | Assignment group | reference of `sys_user_group` | The team that works it, by name. The instance's Group change validation business rule refuses an `assigned_to` outside it; `raise` checks first. |
| `assigned_to` | Assigned to | reference of `sys_user` | The analyst, by name, user ID or email. Must be a member of the assignment group. |
| `affected_user` | Affected user | reference of `sys_user` | The person the incident happened to, by name, user ID or email. |
| `caller` | Caller | reference of `sys_user` | Who reported it. When not given, the instance works it out with a script of its own (usually whoever raises it). |
| `contact_type` | Contact type | string, a choice | Where it came from: SIEM, Email, Phone, Endpoint Security, Firewall, IDS/IPS and so on. |
| `incident_detection_date` | Incident Detection Date | glide_date_time | When it was detected, as YYYY-MM-DD HH:MM:SS in UTC. |
| `cmdb_ci` | Configuration item | reference of `cmdb_ci` | The configuration item (a server or a laptop, say) involved, by name. |
| `business_service` | Service | reference of `cmdb_ci_service` | The service affected, by name. |
| `location` | Location | reference of `cmn_location` | Where it happened, by the location's name. |
| `source_ip` | Source IP | string | Indicators as text: source and destination addresses. |
| `dest_ip` | Destination IP | string | See `source_ip`. |
| `malware_hash` | Malware hash | string | Indicators as text: a file hash, a URL, a referrer, or anything else. |
| `malware_url` | Malware URL | string | See `malware_hash`. |
| `referrer_url` | Referrer URL | string | See `malware_hash`. |
| `other_ioc` | Other IoC | string | See `malware_hash`. |
| `functional_impact` | Functional Impact | choice, a choice | How badly the business can work: Low, Medium, High. |
| `information_impact` | Information Impact | glide_list, a choice | What happened to information, one or more of Privacy Breach, Proprietary Breach, Integrity Loss, with commas between. |
| `recoverability` | Recoverability | choice, a choice | How it can be recovered from: Regular, Supplemented, Extended, Not Recoverable. |
| `attack_vector` | Attack Vector | glide_list of `sn_si_attack_vector` | How the attack came in: records of `sn_si_attack_vector`, by name, with commas between. |
| `alert_rule` | Alert Rule | string | The detection that fired, as text. |
| `alert_sensor` | Alert Sensor | reference of `sn_si_alert_sensor` | The sensor that saw it: a record of `sn_si_alert_sensor`, by name. |
| `external_url` | External URL | url | A link to the incident where it started (a Defender XDR incident, say). |
| `correlation_id` | Correlation ID | string | The source system's id for it, so the two can be matched later. |
| `correlation_display` | Correlation display | string | The source system's name for that id. |
| `parent_security_incident` | Parent security incident | reference of `sn_si_incident` | A security incident this one is part of, by its number. |
| `incident` | Incident | reference of `incident` | A related IT incident, by its number. |
| `watch_list` | Watch list | glide_list of `sys_user` | People told of changes, with commas between. |
| `work_notes` | Work notes | journal_input | A work note, added to the activity on creation. |
| `comments` | Additional comments | journal_input | An additional comment, which the caller can see. |
| `enforce_restriction` | Enforce restriction | boolean | true to keep it to the people and groups in `allowed_members` and `allowed_groups`. |
| `allowed_members` | Allowed members | glide_list of `sys_user` | With `enforce_restriction`, who may see it, with commas between. |
| `allowed_groups` | Allowed groups | glide_list of `sys_user_group` | With `enforce_restriction`, which groups may see it, with commas between. |
| `close_code` | Close code | string, a choice | Why it closed: Investigation completed, Threat mitigated and so on. For closing, not raising. |
| `close_notes` | Close notes | string | What was found and done, on closing. |

## Choices

Give a choice by its value or its label; `1 - High` also by `High`.

### business_criticality

| Value | Label |
| --- | --- |
| `1` | 1 - Critical |
| `2` | 2 - High |
| `3` | 3 - Non-critical |

### category

| Value | Label |
| --- | --- |
| `Confidential personal identity data exposure` | Confidential personal identity data exposure |
| `Criminal activity/investigation` | Criminal activity/investigation |
| `Denial of Service` | Denial of Service |
| `Digital Millennium Copyright Act (DMCA) violation` | Digital Millennium Copyright Act (DMCA) violation |
| `Equipment loss` | Equipment loss |
| `Malicious code activity` | Malicious code activity |
| `No Incident` | No Incident |
| `Policy violation` | Policy violation |
| `Privilege Escalation` | Privilege Escalation |
| `Reconnaissance activity` | Reconnaissance activity |
| `Rogue server or service` | Rogue server or service |
| `Spam source` | Spam source |
| `Phishing` | Phishing |
| `Un-patched vulnerability` | Un-patched vulnerability |
| `Unauthorized access` | Unauthorized access |
| `Web/BBS defacement` | Web/BBS defacement |
| `Shared Intelligence` | Shared Intelligence |
| `failed_login` | Failed Login |
| `lost_laptop` | Lost or stolen laptop |
| `malware` | Malware |
| `insider_breach` | Insider Breach |
| `ai_threat` | AI Threat |

### close_code

| Value | Label |
| --- | --- |
| `100` | Investigation completed |
| `101` | Threat mitigated |
| `102` | Patched vulnerability |
| `1` | Invalid vulnerability |
| `-100` | Not resolved |
| `2` | False positive |

### contact_type

| Value | Label |
| --- | --- |
| `email` | Email |
| `walk-in` | Walk-in |
| `self-service` | Self-service |
| `siem` | SIEM |
| `firewall` | Firewall |
| `ids_ips` | IDS/IPS |
| `endpoint_security` | Endpoint Security |
| `vulnerability_response` | Vulnerability Response |
| `network_monitoring` | Network Monitoring |
| `phone` | Phone |
| `threat_intelligence_security_center` | Threat Intelligence Security Center |

### functional_impact

| Value | Label |
| --- | --- |
| `low` | Low |
| `medium` | Medium |
| `high` | High |

### impact

| Value | Label |
| --- | --- |
| `1` | 1 - High |
| `2` | 2 - Medium |
| `3` | 3 - Low |

### information_impact

| Value | Label |
| --- | --- |
| `privacy_breach` | Privacy Breach |
| `proprietary_breach` | Proprietary Breach |
| `integrity_loss` | Integrity Loss |

### priority

| Value | Label |
| --- | --- |
| `1` | 1 - Critical |
| `2` | 2 - High |
| `3` | 3 - Moderate |
| `4` | 4 - Low |
| `5` | 5 - Planning |

### recoverability

| Value | Label |
| --- | --- |
| `regular` | Regular |
| `supplemented` | Supplemented |
| `extended` | Extended |
| `not_recoverable` | Not Recoverable |

### risk

| Value | Label |
| --- | --- |
| `1` | Very High |
| `2` | High |
| `3` | Moderate |
| `4` | Low |
| `5` | None |

### risk_change

| Value | Label |
| --- | --- |
| `up` | Up |
| `down` | Down |

### severity

| Value | Label |
| --- | --- |
| `1` | 1 - High |
| `2` | 2 - Medium |
| `3` | 3 - Low |

### state

| Value | Label |
| --- | --- |
| `10` | Draft |
| `16` | Analysis |
| `18` | Contain |
| `19` | Eradicate |
| `20` | Recover |
| `100` | Review |
| `3` | Closed |
| `7` | Cancelled |

### subcategory

| Category | Value | Label |
| --- | --- | --- |
| Confidential personal identity data exposure | `27` | Social Security Numbers with or without names |
| Confidential personal identity data exposure | `8` | Identity theft |
| Confidential personal identity data exposure | `6` | Credit card information |
| Confidential personal identity data exposure | `16` | Other |
| Criminal activity/investigation | `15` | Online theft, fraud |
| Criminal activity/investigation | `4` | Child pornography |
| Criminal activity/investigation | `31` | Subpoena, search warrant, or other court order |
| Criminal activity/investigation | `32` | Threatening communication |
| Criminal activity/investigation | `20` | Physical theft, break-in |
| Denial of Service | `26` | Single or distributed (DoS or DDoS) |
| Denial of Service | `12` | Inbound or outbound |
| Denial of Service | `inbound_ddos` | Inbound DDos |
| Denial of Service | `outbound_ddos` | Outbound DDos |
| Denial of Service | `inbound_dos` | Inbound Dos |
| Denial of Service | `outbound_dos` | Outbound Dos |
| Digital Millennium Copyright Act (DMCA) violation | `9` | Illegal distribution of copyrighted or licensed material |
| Digital Millennium Copyright Act (DMCA) violation | `14` | Official DMCA notification from copyright owner or legal representative |
| Digital Millennium Copyright Act (DMCA) violation | `10` | Illegal possession of copyrighted or licensed material |
| Equipment loss | `44` | Lost equipment |
| Equipment loss | `45` | Stolen equipment |
| Malicious code activity | `43` | Botnet |
| Malicious code activity | `24` | Rootkit |
| Malicious code activity | `42` | Worm, virus, Trojan |
| Malicious code activity | `13` | Keylogger |
| No Incident | `41` | When investigation of suspicious activity finds no evidence of a security incident |
| Phishing | `25` | Scam e-mail activity |
| Phishing | `35` | Spear phishing |
| Phishing | `large_campaign` | Large Campaign |
| Policy violation | `5` | Company policy violation |
| Policy violation | `18` | Personnel action/investigation |
| Policy violation | `36` | Violation of code of conduct |
| Priviledge Escalation | `Active Directory Domain Admin` | Active Directory Domain Admin |
| Priviledge Escalation | `Application Admin` | Application Admin |
| Privilege Escalation | `Active Directory Domain Admin` | Active Directory Domain Admin |
| Privilege Escalation | `Application Admin` | Application Admin |
| Reconnaissance activity | `21` | Port scanning |
| Reconnaissance activity | `35` | Unauthorized monitoring |
| Reconnaissance activity | `17` | Other vulnerability scanning |
| Rogue server or service | `23` | Rogue file/FTP server for music, movies, pirated software, etc. |
| Rogue server or service | `2` | Botnet controller |
| Rogue server or service | `19` | Phishing scam web server |
| Spam source | `29` | Spam relay |
| Spam source | `28` | Spam host |
| Un-patched vulnerability | `37` | Vulnerable application |
| Un-patched vulnerability | `40` | Weak or no password on an account |
| Un-patched vulnerability | `38` | Vulnerable operating system |
| Un-patched vulnerability | `39` | Vulnerable web site/service |
| Unauthorized access | `33` | Unauthorized access to data |
| Unauthorized access | `1` | Abuse of access privileges |
| Unauthorized access | `34` | Unauthorized login attempts |
| Unauthorized access | `3` | Brute force password cracking attempts |
| Unauthorized access | `30` | Stolen password(s) |
| Web/BBS defacement | `7` | Defacement of web site |
| Web/BBS defacement | `22` | Redirected web site |
| Web/BBS defacement | `11` | Inappropriate post to BBS, wiki, blog, etc. |
| malware | `ransomeware` | Ransomeware |
| malware | `cc_comm_inbound` | C&C Communication inbound |
| malware | `cc_comm_outbound` | C&C communication outbound |

### substate

| Value | Label |
| --- | --- |
| `1` | Pending Problem |
| `2` | Pending Change |
| `3` | Pending Incident |

### urgency

| Value | Label |
| --- | --- |
| `1` | 1 - High |
| `2` | 2 - Medium |
| `3` | 3 - Low |

## Every field

Settable means `raise` can give it a value. The rest the instance fills in itself (`number`,
`sys_` fields) or keeps read only, such as the MITRE ATT&CK fields, which Security Incident
Response fills from the attack data. A default of (script) is worked out by the instance.

| Field | Label | Type | Defined on | Points to | Settable | Default |
| --- | --- | --- | --- | --- | --- | --- |
| `active` | Active | boolean | task |  | yes | true |
| `activity_due` | Activity due | due_date | task |  | yes |  |
| `additional_assignee_list` | Additional assignee list | glide_list | task | `sys_user` | yes |  |
| `affected_user` | Affected user | reference | sn_si_incident | `sys_user` | yes |  |
| `alert_rule` | Alert Rule | string | sn_si_incident |  | yes |  |
| `alert_sensor` | Alert Sensor | reference | sn_si_incident | `sn_si_alert_sensor` | yes |  |
| `allowed_groups` | Allowed groups | glide_list | sn_si_incident | `sys_user_group` | yes |  |
| `allowed_members` | Allowed members | glide_list | sn_si_incident | `sys_user` | yes |  |
| `approval` | Approval | string | task |  | yes | not requested |
| `approval_history` | Approval history | journal | task |  | yes |  |
| `approval_set` | Approval set | glide_date_time | task |  | yes |  |
| `asset` | Asset | reference | sm_order | `alm_asset` | yes |  |
| `assigned_to` | Assigned to | reference | task | `sys_user` | yes |  |
| `assigned_vendor` | Assigned vendor | reference | sm_order | `core_company` | yes |  |
| `assignment_group` | Assignment group | reference | task | `sys_user_group` | yes |  |
| `attack_vector` | Attack Vector | glide_list | sn_si_incident | `sn_si_attack_vector` | yes |  |
| `automation_activity` | Automation activity | journal | sn_si_incident |  | yes |  |
| `billable` | Billable | boolean | sm_order |  | yes | false |
| `business_criticality` | Business impact | integer | sn_si_incident |  | yes | 3 |
| `business_duration` | Business duration | glide_duration | task |  | no |  |
| `business_service` | Service | reference | task | `cmdb_ci_service` | yes |  |
| `calendar_duration` | Duration | glide_duration | task |  | no |  |
| `caller` | Caller | reference | sm_order | `sys_user` | yes | (script) |
| `category` | Category | string | sm_order |  | yes |  |
| `change_request` | Change request | reference | sn_si_incident | `change_request` | yes |  |
| `close_code` | Close code | string | sn_si_incident |  | yes |  |
| `close_notes` | Close notes | string | task |  | yes |  |
| `closed_at` | Closed | glide_date_time | task |  | no |  |
| `closed_by` | Closed by | reference | task | `sys_user` | no |  |
| `cmdb_ci` | Configuration item | reference | task | `cmdb_ci` | yes |  |
| `comments` | Additional comments | journal_input | task |  | yes |  |
| `comments_and_work_notes` | Comments and Work notes | journal_list | task |  | yes |  |
| `company` | Company | reference | task | `core_company` | yes |  |
| `confidence_score` | Confidence score | decimal | sn_si_incident |  | no |  |
| `contact_type` | Contact type | string | task |  | yes |  |
| `contract` | Contract | reference | task | `ast_contract` | yes |  |
| `correlation_display` | Correlation display | string | task |  | yes |  |
| `correlation_id` | Correlation ID | string | task |  | yes |  |
| `delivery_plan` | Delivery plan | reference | task | `sc_cat_item_delivery_plan` | yes |  |
| `delivery_task` | Delivery task | reference | task | `sc_cat_item_delivery_task` | yes |  |
| `department` | Department | glide_list | sn_si_incident | `cmn_department` | yes |  |
| `description` | Description | string | task |  | yes |  |
| `dest_ip` | Destination IP | string | sn_si_incident |  | yes |  |
| `due_date` | Due date | glide_date_time | task |  | yes |  |
| `enforce_restriction` | Enforce restriction | boolean | sn_si_incident |  | yes | false |
| `escalation` | Escalation | integer | task |  | no | 0 |
| `estimated_end` | Estimated end | glide_date_time | sm_order |  | no |  |
| `expected_end` | Expected end | glide_date_time | sm_order |  | yes |  |
| `expected_start` | Expected start | glide_date_time | task |  | yes |  |
| `external_risk_score` | External risk score | integer | sn_si_incident |  | yes |  |
| `external_url` | External URL | url | sn_si_incident |  | yes |  |
| `follow_up` | Follow up | glide_date_time | task |  | yes |  |
| `functional_impact` | Functional Impact | choice | sn_si_incident |  | yes |  |
| `group_list` | Group list | glide_list | task | `sys_user_group` | yes |  |
| `impact` | Impact | integer | task |  | yes | 3 |
| `incident` | Incident | reference | sn_si_incident | `incident` | yes |  |
| `incident_detection_date` | Incident Detection Date | glide_date_time | sn_si_incident |  | yes |  |
| `information_impact` | Information Impact | glide_list | sn_si_incident |  | yes |  |
| `initiated_from` | Initiated from | reference | sm_order | `task` | yes |  |
| `integration_source` | Integration Source | glide_list | sn_si_incident | `sn_sec_core_integration_item` | yes |  |
| `is_catalog` | Is catalog | boolean | sm_order |  | yes | false |
| `knowledge` | Knowledge | boolean | task |  | yes | false |
| `last_updated_from_src` | Last Updated From Source | choice | sn_si_incident |  | no |  |
| `location` | Location | reference | task | `cmn_location` | yes |  |
| `made_sla` | Made SLA | boolean | task |  | yes | true |
| `malware_hash` | Malware hash | string | sn_si_incident |  | yes |  |
| `malware_url` | Malware URL | string | sn_si_incident |  | yes |  |
| `mitre_data_source` | MITRE ATT&CK Data Source | string | sn_si_incident |  | no |  |
| `mitre_group` | MITRE ATT&CK Adversary Group | string | sn_si_incident |  | no |  |
| `mitre_malware` | MITRE ATT&CK Procedure (Malware) | string | sn_si_incident |  | no |  |
| `mitre_platform` | Platforms(MITRE) | string | sn_si_incident |  | no |  |
| `mitre_tactic` | MITRE ATT&CK Tactic | string | sn_si_incident |  | no |  |
| `mitre_technique` | MITRE ATT&CK Technique | string | sn_si_incident |  | no |  |
| `mitre_tool` | MITRE ATT&CK Procedure (Tool) | string | sn_si_incident |  | no |  |
| `new_pir_respondents` | New respondents | glide_list | sn_si_incident | `sys_user` | no |  |
| `number` | Number | string | task |  | no | (script) |
| `opened_at` | Opened | glide_date_time | task |  | yes | (script) |
| `opened_by` | Opened by | reference | task | `sys_user` | yes | (script) |
| `opened_for` | Opened for | reference | sm_order | `sys_user` | yes | (script) |
| `order` | Order | integer | task |  | yes |  |
| `other_ioc` | Other IoC | string | sn_si_incident |  | yes |  |
| `parent` | Parent | reference | task | `task` | yes |  |
| `parent_security_incident` | Parent security incident | reference | sn_si_incident | `sn_si_incident` | yes |  |
| `phish_email` | Phish Email | reference | sn_si_incident | `sn_si_phishing_email` | no |  |
| `pia` | Post-incident analysis | html | sn_si_incident |  | yes |  |
| `pir` | Post incident report | html | sn_si_incident |  | no |  |
| `pir_respondents` | Request assessments | glide_list | sn_si_incident | `sys_user` | yes |  |
| `prediction` | Machine learning Prediction | string | sn_si_incident |  | no |  |
| `previous_agent` | Previous agent | reference | sm_order | `sys_user` | yes |  |
| `priority` | Priority | integer | task |  | yes | 4 |
| `problem` | Problem | reference | sn_si_incident | `problem` | yes |  |
| `qualification_group` | Qualification group | reference | sm_order | `sys_user_group` | yes |  |
| `reassignment_count` | Reassignment count | integer | task |  | yes | 0 |
| `recoverability` | Recoverability | choice | sn_si_incident |  | yes |  |
| `referrer_url` | Referrer URL | string | sn_si_incident |  | yes |  |
| `request_category` | Category | reference | sm_order | `sm_category` | yes |  |
| `request_type` | Request type | string | sm_order |  | yes |  |
| `requested_due_by` | Requested due by | glide_date_time | sm_order |  | yes |  |
| `risk` | Risk | integer | sn_si_incident |  | yes | 3 |
| `risk_change` | Risk change | string | sn_si_incident |  | yes | down |
| `risk_score` | Risk score | integer | sn_si_incident |  | yes |  |
| `risk_score_override` | Override risk score | boolean | sn_si_incident |  | yes | false |
| `route_reason` | Transfer reason | integer | task |  | no |  |
| `secure_notes` | Secure notes | glide_encrypted | sm_order |  | yes |  |
| `security_incident_self` | Security incident self | reference | sn_si_incident | `sn_si_incident` | no |  |
| `security_tags` | Security tags | glide_list | sn_si_incident | `sn_sec_cmn_security_tag` | no |  |
| `service_offering` | Service offering | reference | task | `service_offering` | yes |  |
| `severity` | Severity | integer | sn_si_incident |  | yes | 2 |
| `short_description` | Short description | string | task |  | yes |  |
| `skills` | Skills | glide_list | task | `cmn_skill` | yes |  |
| `sla_due` | SLA due | due_date | task |  | yes |  |
| `sla_suspended` | Suspended | boolean | sm_order |  | no | false |
| `sla_suspended_for` | Suspended for | string | sm_order |  | yes |  |
| `sla_suspended_on` | Suspended on | glide_date_time | sm_order |  | yes |  |
| `sla_suspended_reason` | Suspended reason | string | sm_order |  | yes |  |
| `source_ip` | Source IP | string | sn_si_incident |  | yes |  |
| `spam` | Spam | boolean | sm_order |  | no | false |
| `special_access_read` | Read access | glide_list | sn_si_incident | `sys_user` | yes |  |
| `special_access_write` | Privileged access | glide_list | sn_si_incident | `sys_user` | yes |  |
| `state` | State | integer | task |  | yes | (script) |
| `subcategory` | Subcategory | string | sm_order |  | yes |  |
| `substate` | Substate | integer | sm_order |  | yes |  |
| `sys_class_name` | Task type | sys_class_name | task |  | no | (script) |
| `sys_created_by` | Created by | string | task |  | no |  |
| `sys_created_on` | Created | glide_date_time | task |  | no |  |
| `sys_domain` | Domain | domain_id | task |  | no | global |
| `sys_domain_path` | Domain Path | domain_path | task |  | no | / |
| `sys_id` | Sys ID | GUID | sn_si_incident |  | no |  |
| `sys_mod_count` | Updates | integer | task |  | no |  |
| `sys_updated_by` | Updated by | string | task |  | no |  |
| `sys_updated_on` | Updated | glide_date_time | task |  | no |  |
| `task_created` | Task created | boolean | sm_order |  | no | false |
| `task_effective_number` | Effective number | string | task |  | no |  |
| `template` | Template | reference | sm_order | `cmdb_model` | yes |  |
| `template_workflow_invoked` | Template Workflow Invoked | boolean | sm_order |  | yes | false |
| `time_worked` | Time worked | timer | task |  | yes |  |
| `universal_request` | Universal Request | reference | task | `task` | yes |  |
| `upon_approval` | Upon approval | string | task |  | yes | proceed |
| `upon_reject` | Upon reject | string | task |  | yes | cancel |
| `urgency` | Urgency | integer | task |  | yes | 3 |
| `user_input` | User input | user_input | task |  | yes |  |
| `vendor_reference` | Vendor reference | string | sm_order |  | yes |  |
| `watch_list` | Watch list | glide_list | task | `sys_user` | yes |  |
| `work_end` | Actual end | glide_date_time | task |  | yes |  |
| `work_notes` | Work notes | journal_input | task |  | yes |  |
| `work_notes_list` | Work notes list | glide_list | task | `sys_user` | yes |  |
| `work_start` | Actual start | glide_date_time | task |  | yes |  |
