@drv-037 @cli
Feature: A ticket's type is validated, and an absent type is an ordinary ticket
  drv-037 added a `type` to a ticket's spec. `ticket` is the default, an ordinary
  unit of work. The drv-037 `codebase` ledger type is retired (drv-075, see
  features/ledger-retirement), so what remains is: an absent type changes nothing,
  and an unknown type fails loudly.

  Rule: An absent type leaves every existing ticket an ordinary ticket

    Scenario: A ticket authored with no type behaves exactly as today
      Given a ticket authored with no type field
      Then it loads as an ordinary ticket resting in Running

  Rule: The type field is validated

    Scenario: An unknown ticket type is rejected
      Given a spec hand-edited with an unknown type
      Then loading the ticket is rejected with a clear message
