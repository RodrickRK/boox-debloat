# Device files

Each file here is one reviewed tablet. The app picks the file whose `match` fits the connected tablet; a tablet without one gets only the standard Android extras that are safe everywhere.

## Format

```json
{
  "name": "X6 (Boyue)",
  "match": { "model": ["X6"], "brand": ["Boyue"], "packages": ["com.boyue.app.byreader"] },
  "features": {
    "sleepPicture": { "width": 758, "height": 1024 },
    "sleepCheck": true,
    "deGoogle": true,
    "playStore": true
  },
  "remove":    [ { "id": "com.example.app", "name": "Example", "why": "One line on why it's safe to remove" } ],
  "disable":   [ ... ],
  "protected": [ ... ],
  "google":    [ ... ]
}
```

- **`match`**: `model` is `ro.product.model`. Add `brand` (`ro.product.brand` or `ro.product.manufacturer`) or `packages` (apps that must be on the tablet) when the model name is generic, so another tablet with the same name doesn't get this list.
- **`features`**: leave a feature out unless you've checked it on the tablet. `sleepPicture` is the sleep screen's size, `sleepCheck` warns when Onyx sync is removed, `deGoogle` and `playStore` turn on the Google parts. All of these are Onyx-only so far.
- **`remove`**: the reviewed "bloat" tier. These can be removed without warnings, on Android 5 and later.
- **`disable`**: optional apps that are turned off, not removed.
- **`protected`**: apps the tablet needs. They're never removed, whatever a request asks. Always list the home screen, the reader, and anything the sleep screen or updates use.
- **`google`**: only for tablets with `deGoogle`; removed only through De-Google.

## From a draft to a reviewed file

1. On the tablet, open the app's **Tablet** tab and choose **Help add this tablet**. It gives a draft file with the safe extras filled in and every other firmware app under `unreviewed`.
2. Give the file a short name, like `boyue-x6.json`.
3. Move apps from `unreviewed` into `remove` only after removing them **on a real tablet** and checking that nothing broke: the home screen, the library, the sleep screen, Wi-Fi, updates and the tablet's own settings. Write a `why` for each.
4. Put the home screen, the reader and anything you're unsure about in `protected`.
5. Delete the `unreviewed` list. Apps that aren't in any list stay available as unreviewed, behind the warnings.
6. Run `go test ./...`. The tests check that no app is in two lists, every app has a name and a reason, and nothing the tablet needs is offered for removal.
