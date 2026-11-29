// The live children of the isolated browser, at most `MAX_LIVE` at once. Each
// child is a whole web content process with its own memory, so the number is
// bounded in native code, not left to the page: opening one more closes the
// least recently used one, which the dashboard is told about (its card shows
// the page again on its next open).

/// The most native browser children that exist at once.
pub const MAX_LIVE: usize = 3;

pub struct Pool<T> {
    /// Least recently used first.
    entries: Vec<(String, T)>,
}

impl<T> Default for Pool<T> {
    fn default() -> Self {
        Self {
            entries: Vec::new(),
        }
    }
}

impl<T> Pool<T> {
    #[cfg(test)]
    pub fn len(&self) -> usize {
        self.entries.len()
    }

    pub fn contains(&self, id: &str) -> bool {
        self.entries.iter().any(|(key, _)| key == id)
    }

    /// The child `id` names, made the most recently used.
    pub fn touch(&mut self, id: &str) -> Option<&mut T> {
        let at = self.entries.iter().position(|(key, _)| key == id)?;
        let entry = self.entries.remove(at);
        self.entries.push(entry);
        self.entries.last_mut().map(|(_, value)| value)
    }

    /// The child `id` names, without changing its place.
    pub fn peek(&self, id: &str) -> Option<&T> {
        self.entries
            .iter()
            .find(|(key, _)| key == id)
            .map(|(_, value)| value)
    }

    /// Frees a place for a new child `id` before it is built: a full pool
    /// without `id` gives up its least recently used child, which the caller
    /// closes. Closing first keeps the number of live children at the cap
    /// even during the build.
    pub fn make_room(&mut self, id: &str) -> Option<(String, T)> {
        if self.contains(id) || self.entries.len() < MAX_LIVE {
            return None;
        }
        Some(self.entries.remove(0))
    }

    /// Like `peek`, for changing the child.
    pub fn peek_mut(&mut self, id: &str) -> Option<&mut T> {
        self.entries
            .iter_mut()
            .find(|(key, _)| key == id)
            .map(|(_, value)| value)
    }

    /// Adds `value` as the most recently used child. A full pool gives up its
    /// least recently used one, which the caller closes. An `id` already in
    /// the pool is replaced and handed back as that evicted pair.
    pub fn insert(&mut self, id: &str, value: T) -> Option<(String, T)> {
        let evicted = if let Some(at) = self.entries.iter().position(|(key, _)| key == id) {
            Some(self.entries.remove(at))
        } else if self.entries.len() >= MAX_LIVE {
            Some(self.entries.remove(0))
        } else {
            None
        };
        self.entries.push((id.to_owned(), value));
        evicted
    }

    pub fn remove(&mut self, id: &str) -> Option<T> {
        let at = self.entries.iter().position(|(key, _)| key == id)?;
        Some(self.entries.remove(at).1)
    }

    pub fn drain(&mut self) -> Vec<(String, T)> {
        std::mem::take(&mut self.entries)
    }

    #[cfg(test)]
    pub fn ids(&self) -> Vec<String> {
        self.entries.iter().map(|(key, _)| key.clone()).collect()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_cap_is_three_and_a_fourth_child_evicts_the_least_recently_used() {
        assert_eq!(MAX_LIVE, 3);
        let mut pool = Pool::default();
        assert!(pool.insert("a", 1).is_none());
        assert!(pool.insert("b", 2).is_none());
        assert!(pool.insert("c", 3).is_none());
        assert_eq!(pool.len(), 3);
        assert_eq!(pool.insert("d", 4), Some(("a".to_owned(), 1)));
        assert_eq!(pool.len(), 3);
        assert_eq!(pool.ids(), ["b", "c", "d"]);
    }

    #[test]
    fn use_refreshes_a_childs_place() {
        let mut pool = Pool::default();
        for (id, value) in [("a", 1), ("b", 2), ("c", 3)] {
            pool.insert(id, value);
        }
        assert_eq!(pool.touch("a").copied(), Some(1));
        assert_eq!(pool.insert("d", 4), Some(("b".to_owned(), 2)));
        assert_eq!(pool.ids(), ["c", "a", "d"]);
        assert!(pool.touch("missing").is_none());
        // `peek` reads without refreshing.
        assert_eq!(pool.peek("c").copied(), Some(3));
        assert_eq!(pool.ids(), ["c", "a", "d"]);
    }

    #[test]
    fn inserting_a_known_id_replaces_it_and_never_grows_the_pool() {
        let mut pool = Pool::default();
        pool.insert("a", 1);
        pool.insert("b", 2);
        assert_eq!(pool.insert("a", 9), Some(("a".to_owned(), 1)));
        assert_eq!(pool.len(), 2);
        assert_eq!(pool.ids(), ["b", "a"]);
    }

    #[test]
    fn make_room_evicts_only_for_a_new_child_of_a_full_pool() {
        let mut pool = Pool::default();
        for (id, value) in [("a", 1), ("b", 2)] {
            pool.insert(id, value);
        }
        assert!(pool.make_room("c").is_none(), "a place is free");
        pool.insert("c", 3);
        assert!(pool.make_room("b").is_none(), "a known child needs no place");
        assert_eq!(pool.len(), 3);
        assert_eq!(pool.make_room("d"), Some(("a".to_owned(), 1)));
        assert_eq!(pool.len(), 2);
        assert!(pool.insert("d", 4).is_none());
        assert_eq!(pool.ids(), ["b", "c", "d"]);
    }

    #[test]
    fn remove_and_drain_empty_the_pool() {
        let mut pool = Pool::default();
        pool.insert("a", 1);
        pool.insert("b", 2);
        assert_eq!(pool.remove("a"), Some(1));
        assert!(!pool.contains("a"));
        assert_eq!(pool.remove("a"), None);
        assert_eq!(pool.drain(), vec![("b".to_owned(), 2)]);
        assert_eq!(pool.len(), 0);
    }
}
